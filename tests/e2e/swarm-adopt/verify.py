#!/usr/bin/env python3
"""Oracle: user.adopt brings a fresh node into the swarm, on the node that
holds the User's key in one call, and through a member without it once the
User answers there.

The driver's record first:

- the User's adoption of sa2 on node1 answered node1's membership of sa2,
  and a second adoption of sa2 was refused as "node is already a
  swarm member" (user.ErrNodeAlreadyMember);
- while the adoption of sa4 through sa3, a member without the key, waited,
  the call had not ended, sa4 was still `fresh`, sa3 listed exactly one
  request of sa4, open, and held one signature of sa4 and no membership of
  it;
- the User's answer on node1 completed it: the membership names the User as
  issuer and sa4 as subject.

Then what the nodes hold now, each asked on its own token: sa2 and sa4 are
`claimed`, sa2 by node1's membership and sa4 by the User's, each with the
member role alone, and within a window every node lists the four, holds one
membership of each by the issuer ISSUER names, and holds
exactly one join request of each of sa2, sa3 and sa4, fulfilled, so the refused
second adoption filed none; sa2 is linked to node1, sa3 to node1 and sa4, and
sa4 to sa3.

why node1 issues sa2's and sa3's memberships: node1 holds the manager role
from user.bootstrap and both joins through it ask for no power, so the carrier
node proposes and signs the membership itself (proposeJoin,
mod/user/src/join_filing.go). sa3 is a member without the manager role, so the
User issues sa4's.

why the roster is a superset: sa2, sa3 and sa4 are this scenario's own nodes,
but a world that ran other tests first may hold members they brought in
(`adopt-node`'s node2), and the swarm state carries them to every node.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

NAMES = ("node1", "sa2", "sa3", "sa4")
# the members each node holds a live link to once the adoptions are over: the
# one that brought it in, and the ones it brought in
LINKED = {"node1": ("sa2", "sa3"), "sa2": ("node1",),
          "sa3": ("node1", "sa4"), "sa4": ("sa3",)}
# the issuer of each node's membership: the User, or the manager node that
# carried a join for no power
ISSUER = {"node1": "user", "sa2": "node1", "sa3": "node1", "sa4": "user"}
REFUSAL = "node is already a swarm member"
# why one clause: a Membership carries exactly the member role
# (api/user/membership.go).
MEMBER = "mod.user.swarm_member_role"
# why a window: the swarm state reaches the other members by sync, and sa2
# was never told where sa3 and sa4 are.
CONVERGE = 60.0
POLL = 1.0


def issuer(name: str, ids: dict, user: str) -> str:
    """The identity ISSUER names for the membership of `name`."""
    return user if ISSUER[name] == "user" else ids[ISSUER[name]]


async def view(node: dict, ids: dict, user: str) -> dict:
    """The roster, the linked members, the memberships of each node by its
    issuer and the join requests of the three joined nodes that `node` holds,
    on its own token."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        members = await c.user.swarm_status()
        return {
            "members": sorted(str(m.identity) for m in members if m.identity is not None),
            "linked": sorted(str(m.identity) for m in members
                             if m.linked and m.identity is not None),
            "memberships": {n: len(await joinreq.memberships(c, ids[n], issuer(n, ids, user)))
                            for n in NAMES},
            "requests": {n: [s for _, s in await joinreq.join_requests(c, ids[n])]
                         for n in NAMES[1:]},
        }


def gaps(views: dict, ids: dict) -> list:
    """Every way the nodes' views still lack the four members, one
    membership each, one fulfilled request each of sa2, sa3 and sa4, and
    the links the adoptions made."""
    out = []
    for name, v in views.items():
        missing = [n for n in NAMES if ids[n] not in v["members"]]
        if missing:
            out.append(f"{name} does not list {', '.join(missing)} as members")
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
    assert f["adopted"] == {"issuer": ids["node1"], "subject": ids["sa2"]}, (
        f"the User's adoption of sa2 answered {f['adopted']}, not node1's membership of sa2")
    assert REFUSAL in f["again"], (
        f"the second adoption of sa2 was {f['again']!r}, not a refusal that reads {REFUSAL!r}")

    w = f["waiting"]
    assert not w["ended"], (
        "the adoption through sa3 ended although the User had not answered: "
        "a member without the key completed it")
    assert w["sa4_state"] == "fresh", (
        f"sa4 is {w['sa4_state']!r} while its request waits, not fresh (a partial membership)")
    assert [s for _, s in w["requests"]] == [joinreq.OPEN], (
        f"sa3 lists {w['requests']} of sa4 while the adoption waits, not one open request")
    assert w["sa4_signatures"] == 1, (
        f"sa3 holds {w['sa4_signatures']} signatures of sa4 while the adoption waits, not one")

    assert f["answered"] == {"issuer": user, "subject": ids["sa4"]}, (
        f"the User's answer on node1 completed {f['answered']}, not the User's membership of sa4")


async def check_state(nodes: dict, ids: dict, user: str) -> None:
    for name in ("sa2", "sa4"):
        node = nodes[name]
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            info = await c.user.info()
        # note: user_id is the issuer of the active contract (astral-py).
        want = issuer(name, ids, user)
        assert info.state == "claimed" and str(info.user_id) == want, (
            f"{name} is {info.state!r} under {info.user_id!s}, not claimed by {ISSUER[name]} {want}")
        assert str(info.node_id) == ids[name], f"{name}'s contract names {info.node_id}, not {name}"
        actions = [p.type for p in info.contract.contract.clauses]
        assert actions == [MEMBER], f"{name}'s contract carries {actions}, not the member role alone"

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

    print("oracle: the User adopted sa2 in one call on node1 and a second call was refused; "
          "sa4's adoption through sa3 waited for the User's answer on node1; all four nodes "
          "list the four members, each with one membership by its issuer")


asyncio.run(main())
