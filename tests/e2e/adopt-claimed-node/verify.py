#!/usr/bin/env python3
"""Oracle: a node User B owns refuses the first User's adoption, and stays B's.

Judged from the driver's recorded outcome and the nodes' own state:

- the first User's `user.adopt` of acn-b2 on node1 was refused as "node already
  claimed" (user.ErrAlreadyClaimed, which acn-b2's OpJoin answers to node1's
  invitation while the node holds an active contract, before it asks node1);
- acn-b2 is still `claimed` in User B's swarm, holds the contract it held
  before (same contract id, issued by acn-b1) and lists acn-b1, never node1;
- acn-b1 still lists acn-b2 in B's roster;
- node1, as the first User, does not list acn-b2 and holds no join request of
  it: acn-b2 refused before it called user.carry_join.

why acn-b1 issues acn-b2's contract: acn-b1 holds the manager role from
user.bootstrap and acn-b2 joined through it for no power, so the carrier node
proposes and signs the membership itself (proposeJoin,
mod/user/src/join_filing.go); acn-b1's own contract is B's and roots it.
"""
import asyncio

import astral

from lib import joinreq
from lib.sessionio import load

REFUSAL = "node already claimed"


def roster(members) -> set:
    return {str(m.identity) for m in members if m.identity is not None}


async def main():
    doc = load()
    n1, b1, b2 = (doc["nodes"][n] for n in ("node1", "acn-b1", "acn-b2"))
    facts = doc["facts"]
    a_id, b_id = facts["user_id"], facts["acn_user_id"]
    out = facts["acn_adopt_outcome"]
    print(f"oracle: driver recorded {out}")

    assert not out.startswith("answered"), (
        f"the first User's adoption of acn-b2 was answered ({out}); a "
        "claimed node must refuse")
    assert REFUSAL in out, (
        f"the adoption of a claimed node was refused, but not as {REFUSAL!r}: "
        f"{out!r}")

    # acn-b2, with its own token: the question is what the node holds
    async with await astral.connect(b2["endpoint"], token=b2["token"]) as c:
        i = await c.user.info()
        members2 = roster(await c.user.swarm_status())
    assert i.state == "claimed", f"acn-b2 is {i.state!r}, not claimed"
    # note: user_id is the issuer of the active contract (astral-py).
    assert str(i.user_id) == b1["identity"], (
        f"acn-b2's contract is issued by {i.user_id!s}, not acn-b1 {b1['identity']} "
        f"of User B {b_id} (the first User is {a_id})")
    assert str(i.contract_id) == facts["acn_contract_id"], (
        f"acn-b2's contract is {i.contract_id}, no longer the recorded "
        f"{facts['acn_contract_id']}")
    assert b1["identity"] in members2 and n1["identity"] not in members2, (
        f"acn-b2's roster {sorted(members2)} is not B's (acn-b1 in, node1 out)")

    async with await astral.connect(b1["endpoint"], token=facts["acn_user_token"]) as c:
        members_b = roster(await c.user.swarm_status())
    assert {b1["identity"], b2["identity"]} <= members_b, (
        f"User B's roster {sorted(members_b)} lost acn-b2")

    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as c:
        members_a = roster(await c.user.swarm_status())
        requests = await joinreq.join_requests(c, b2["identity"])
    assert b2["identity"] not in members_a, (
        f"the first User's roster {sorted(members_a)} lists acn-b2")
    assert not requests, f"node1 holds join requests of acn-b2: {requests}"

    print(f"oracle: the adoption of acn-b2 refused ({out}); acn-b2 "
          f"still User B's ({b_id[:8]}…) under the same contract, in B's "
          "roster and not in the first User's")


asyncio.run(main())
