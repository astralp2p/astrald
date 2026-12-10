#!/usr/bin/env python3
"""Oracle: user.adopt brings a fresh node into the swarm, on the node that
holds the User's key in one call, and through a member without it once the
User answers there.

The driver's record first:

- the User's adoption of node2 on node1 answered the User's membership of
  node2, and a second adoption of node2 was refused as "node is already a
  swarm member" (user.ErrNodeAlreadyMember);
- while the adoption of node4 through node3, a member without the key, waited,
  the call had not ended, node4 was still `fresh`, node3 listed exactly one
  request of node4, open, and held one signature of node4 and no membership of
  it;
- the User's answer on node1 completed it: the membership names the User as
  issuer and node4 as subject.

Then what the nodes hold now, each asked on its own token: node2 and node4 are
`claimed` by the User, each with the member tier alone, and within a window
every node lists exactly the four members, holds the User's one membership of
each, and holds exactly one join request of each of node2, node3 and node4,
fulfilled, so the refused second adoption filed none; node2 is linked to
node1, node3 to node1 and node4, and node4 to node3.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

NAMES = ("node1", "node2", "node3", "node4")
# the members each node holds a live link to once the adoptions are over: the
# one that brought it in, and the ones it brought in
LINKED = {"node1": ("node2", "node3"), "node2": ("node1",),
          "node3": ("node1", "node4"), "node4": ("node3",)}
REFUSAL = "node is already a swarm member"
# why one permit: a membership carries exactly its tier's permit
# (api/user/membership.go), so the tier is the action of the one permit.
MEMBER = "mod.user.member_action"
# why a window: the swarm state reaches the other members by sync, and node2
# was never told where node3 and node4 are.
CONVERGE = 60.0
POLL = 1.0


async def view(node: dict, ids: dict, user: str) -> dict:
    """The roster, the linked members, the User's memberships and the join
    requests of the three joined nodes that `node` holds, on its own token."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        members = await c.user.swarm_status()
        return {
            "members": sorted(str(m.identity) for m in members if m.identity is not None),
            "linked": sorted(str(m.identity) for m in members
                             if m.linked and m.identity is not None),
            "memberships": {n: len(await joinreq.memberships(c, ids[n], user)) for n in NAMES},
            "requests": {n: [s for _, s in await joinreq.join_requests(c, ids[n])]
                         for n in NAMES[1:]},
        }


def gaps(views: dict, ids: dict) -> list:
    """Every way the nodes' views still differ from four members, one
    membership each, one fulfilled request each of node2, node3 and node4, and
    the links the adoptions made."""
    out = []
    for name, v in views.items():
        if v["members"] != sorted(ids.values()):
            out.append(f"{name} lists {len(v['members'])} members, not the four")
        for peer in LINKED[name]:
            if ids[peer] not in v["linked"]:
                out.append(f"{name} has no live link to {peer}")
        for n, count in v["memberships"].items():
            if count != 1:
                out.append(f"{name} holds {count} memberships of {n}, not one")
        for n, statuses in v["requests"].items():
            if statuses != [joinreq.FULFILLED]:
                out.append(f"{name} lists {statuses} for the join requests of {n}, not one fulfilled")
    return out


async def settled(nodes: dict, ids: dict, user: str) -> list:
    """The gaps left when the views close them or the window ends."""
    deadline = time.monotonic() + CONVERGE
    while True:
        views = {n: await view(nodes[n], ids, user) for n in NAMES}
        left = gaps(views, ids)
        if not left or time.monotonic() >= deadline:
            return left
        await asyncio.sleep(POLL)


def check_record(f: dict, ids: dict, user: str) -> None:
    assert f["adopted"] == {"issuer": user, "subject": ids["node2"]}, (
        f"the User's adoption of node2 answered {f['adopted']}, not the User's membership of node2")
    assert REFUSAL in f["again"], (
        f"the second adoption of node2 was {f['again']!r}, not a refusal that reads {REFUSAL!r}")

    w = f["waiting"]
    assert not w["ended"], (
        "the adoption through node3 ended although the User had not answered: "
        "a member without the key completed it")
    assert w["node4_state"] == "fresh", (
        f"node4 is {w['node4_state']!r} while its request waits, not fresh (a partial membership)")
    assert [s for _, s in w["requests"]] == [joinreq.OPEN], (
        f"node3 lists {w['requests']} of node4 while the adoption waits, not one open request")
    assert w["node4_signatures"] == 1, (
        f"node3 holds {w['node4_signatures']} signatures of node4 while the adoption waits, not one")

    assert f["answered"] == {"issuer": user, "subject": ids["node4"]}, (
        f"the User's answer on node1 completed {f['answered']}, not the User's membership of node4")


async def check_state(nodes: dict, ids: dict, user: str) -> None:
    for name in ("node2", "node4"):
        node = nodes[name]
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            info = await c.user.info()
        assert info.state == "claimed" and str(info.user_id) == user, (
            f"{name} is {info.state!r} under {info.user_id!s}, not claimed by the User {user}")
        assert str(info.node_id) == ids[name], f"{name}'s contract names {info.node_id}, not {name}"
        actions = [p.action for p in info.contract.contract.permits]
        assert actions == [MEMBER], f"{name}'s contract permits {actions}, not the member tier alone"

    left = await settled(nodes, ids, user)
    assert not left, (f"the swarm is not what the adoptions made it, {CONVERGE:.0f} s after: "
                      + "; ".join(left))


async def main():
    doc = load()
    nodes = {n: doc["nodes"][n] for n in NAMES}
    ids = {n: nodes[n]["identity"] for n in NAMES}
    user = doc["facts"]["user_id"]

    check_record(doc["facts"]["swarm_adopt"], ids, user)
    await check_state(nodes, ids, user)

    print("oracle: the User adopted node2 in one call on node1 and a second call was refused; "
          "node4's adoption through node3 waited for the User's answer on node1; all four nodes "
          "list the four members, each with the User's one membership")


asyncio.run(main())
