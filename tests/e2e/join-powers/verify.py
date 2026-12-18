#!/usr/bin/env python3
"""Oracle: each power buys exactly the roles it names, a manager node that
holds no key issues memberships, and a word that is no power is refused.

The oracle reads node1's SwarmState itself, as the User, and never takes a
membership from the driver alone:

- `jp-trusted` (asked `manage_user_data` through node1): one membership,
  issued by node1's node key, carrying the member and trusted-member roles;
- `jp-manager` (asked `manage_swarm`): one membership issued by the User,
  carrying the member and manager roles;
- `jp-leaf` (no power, through `jp-manager`) and `jp-adopted` (adopted by
  `jp-manager` for `manage_user_data`): memberships issued by `jp-manager`'s
  node key, carrying the member role alone and the member and trusted-member
  roles. A manager node issues what a node may issue, so it admits and issues
  without the User's key;
- each membership the driver was handed is the one the set holds;
- the roster of node1 and the roster of `jp-manager` list the six members and
  not `jp-spare`;
- `jp-spare`, which was refused three joins and one adoption for a word that
  is no power, answered each with `"<word>" is not a power`, naming the first
  word in sorted order that is none, and it is not claimed.

Why each membership carries two roles at most: `NewMembership` writes the
member role and the highest power role named.
"""
import asyncio
import time

import astral

from lib import claim, joinreq
from lib.sessionio import load

SYNC = 60.0
POLL = 1.0


def roles(membership: dict) -> list:
    return sorted(p["Type"] for p in membership["Contract"]["Clauses"])


def delegations(membership: dict) -> set:
    return {p["Delegation"] for p in membership["Contract"]["Clauses"]}


async def one(c, subject: str, issuer: str, deadline: float) -> list:
    """The memberships of `issuer` for `subject` node1's set holds, once it
    holds any, or at the deadline."""
    while True:
        found = await joinreq.memberships(c, subject, issuer)
        if found or time.monotonic() >= deadline:
            return found
        await asyncio.sleep(POLL)


async def roster(endpoint: str, token: str, want: set, deadline: float) -> set:
    while True:
        async with await astral.connect(endpoint, token=token) as c:
            got = {str(m.identity) for m in await c.user.swarm_status()}
        if got == want or time.monotonic() >= deadline:
            return got
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]
    ids = {n: nodes[n]["identity"] for n in nodes}
    user_id, user_token = f["user_id"], f["user_token"]
    jp = f["join_powers"]

    # who issues each membership, and the roles it must carry
    expect = {
        "trusted": ("jp-trusted", ids["node1"], [claim.MEMBER, claim.TRUSTED_MEMBER]),
        "manager": ("jp-manager", user_id, [claim.MEMBER, claim.MANAGER]),
        "leaf": ("jp-leaf", ids["jp-manager"], [claim.MEMBER]),
        "adopted": ("jp-adopted", ids["jp-manager"], [claim.MEMBER, claim.TRUSTED_MEMBER]),
    }
    deadline = time.monotonic() + SYNC
    async with await astral.connect(nodes["node1"]["endpoint"], token=user_token) as c:
        for key, (name, issuer, want) in expect.items():
            handed = jp["answers"][key]
            assert "error" not in handed, f"{name}: the call for its membership ended: {handed['error']}"
            held = await one(c, ids[name], issuer, deadline)
            assert len(held) == 1, (
                f"{name}: node1's set holds {len(held)} membership(s) of it issued by "
                f"{issuer}, want one")
            got = held[0]
            assert roles(got) == sorted(want), (
                f"{name}: the membership carries {roles(got)}, want {sorted(want)}")
            assert delegations(got) == {0}, (
                f"{name}: the roles carry delegation {delegations(got)}, want 0")
            assert handed["Contract"] == got["Contract"], (
                f"{name}: the join answered a membership the set does not hold:\n"
                f"{handed['Contract']}\n{got['Contract']}")
            # why: a membership that holds one issuer's signature only is no
            # membership; the joiner signs it and so does its issuer
            assert got.get("IssuerSig") and got.get("SubjectSig"), (
                f"{name}: the membership is not signed by both parties")
            # why every possible issuer: a second membership would promote or
            # shadow the first (ErrNodeAlreadyMember)
            total = sum([len(await joinreq.memberships(c, ids[name], i))
                         for i in (user_id, ids["node1"], ids["jp-manager"])])
            assert total == 1, f"{name}: the set holds {total} memberships of it, want one"

    refusals = jp["refusals"]
    for name, word in (("join trusted", "trusted"), ("join manager", "manager"),
                       ("join list", "owner"), ("adopt trusted", "trusted")):
        r = refusals[name]
        assert r["outcome"] == "refused" and r["message"] == f'"{word}" is not a power', (
            f"{name}: want the refusal '\"{word}\" is not a power', got {r['outcome']}: {r['message']!r}")
    spare = nodes["jp-spare"]
    async with await astral.connect(spare["endpoint"], token=spare["token"]) as c:
        state = (await c.user.info()).state
    assert state != "claimed", f"jp-spare reads itself {state!r} after refused joins"

    want = {ids[n] for n in ("node1", "node2", "jp-trusted", "jp-manager", "jp-leaf", "jp-adopted")}
    r1 = await roster(nodes["node1"]["endpoint"], user_token, want, deadline)
    assert r1 == want, f"node1's roster is {sorted(r1)}, want {sorted(want)}"
    mgr = nodes["jp-manager"]
    rm = await roster(mgr["endpoint"], mgr["token"], want, deadline)
    assert rm == want, f"jp-manager's roster is {sorted(rm)}, want {sorted(want)}"
    assert ids["jp-spare"] not in r1 | rm, "jp-spare is in a roster"

    print("oracle: manage_user_data issued member+trusted-member, manage_swarm member+manager; "
          "jp-manager's node key issued two memberships; a word that is no power was refused 4 times")


asyncio.run(main())
