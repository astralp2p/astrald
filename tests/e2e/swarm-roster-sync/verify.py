#!/usr/bin/env python3
"""Oracle: node3's join through node1 reaches node2, and node3 learns the swarm.

node2 was never told node3's endpoint, so each check below on node2 holds
only if the swarm carried node3's membership and endpoint to its sibling
(astral-docs user-and-swarm.md "Swarm"):

- node2's SwarmState holds node1's membership of node3, read through
  `user.follow_swarm_state`: the entry reached node2 by SwarmState sync alone;
- node2's swarm_status lists node3 as linked, and node2's nodes.links holds a
  link to node3;
- node3 is claimed under node1's membership, which the User's roots;
- node3's SwarmState holds the memberships of node1 (the User's) and node2
  (node1's), and its swarm_status lists node1 and node2, both linked.

why node1 issues node2's and node3's memberships: node1 holds the manager role
from user.bootstrap and both joined through it for no power, so the carrier
node proposes and signs the membership itself (proposeJoin,
mod/user/src/join_filing.go).
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load


# why a window rather than an instant: the sync that follows a join is
# asynchronous (adopt-node's await_sibling waits the same way).
# Live, node2 linked node3 within 0.5-1 s; 30 s still fails a roster that
# never arrives.
CONVERGE = 30.0
POLL = 1.0


def linked(members) -> set:
    return {str(m.identity) for m in members
            if m.linked and m.identity is not None}


async def until(probe, want):
    """Poll probe() until want(result) or CONVERGE runs out; the last result."""
    deadline = time.monotonic() + CONVERGE
    got = await probe()
    while not want(got) and time.monotonic() < deadline:
        await asyncio.sleep(POLL)
        got = await probe()
    return got


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    user_id = doc["facts"]["user_id"]
    id1, id2, id3 = n1["identity"], n2["identity"], n3["identity"]

    # why node2's own token: the question is what node2 itself believes, and a
    # User session on node1 would only answer for node1.
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        held = await until(lambda: joinreq.memberships(c, id3, id1), bool)
        assert held, (
            f"node2's swarm state holds no membership of node3 {id3} within "
            f"{CONVERGE:.0f} s (the join never reached a sibling through "
            "SwarmState)")

        async def view():
            sibs = linked(await c.user.swarm_status())
            links = {str(l.remote_identity)
                     for l in await c.nodes.links(experimental=True)
                     if l.remote_identity is not None}
            return sibs, links
        sibs2, links2 = await until(
            view, lambda v: id3 in v[0] and id3 in v[1])
    assert id3 in sibs2, (
        f"node2 does not list node3 {id3} as a linked sibling within "
        f"{CONVERGE:.0f} s; linked: {sorted(sibs2) or 'none'} "
        "(roster sync to a sibling regression)")
    assert id3 in links2, (
        f"node2 holds no link to node3 {id3} within {CONVERGE:.0f} s; "
        f"links: {sorted(links2) or 'none'} — node2 was never told node3's "
        "endpoint, so the swarm did not propagate it")

    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        i3 = await c.user.info()
        # note: user_id is the issuer of the active contract (astral-py).
        assert i3.state == "claimed" and str(i3.user_id) == id1, (
            f"node3 is {i3.state!r} under {i3.user_id!s}, not claimed under "
            f"node1 {id1}")

        for sibling, issuer in ((id1, user_id), (id2, id1)):
            held = await until(
                lambda: joinreq.memberships(c, sibling, issuer), bool)
            assert held, (
                f"node3's swarm state holds no membership of {sibling} within "
                f"{CONVERGE:.0f} s (the joiner never received the swarm)")

        async def roster():
            return linked(await c.user.swarm_status())
        sibs3 = await until(roster, lambda s: {id1, id2} <= s)
    assert {id1, id2} <= sibs3, (
        f"node3's linked siblings {sorted(sibs3) or 'none'} lack "
        f"{sorted({id1, id2} - sibs3)} within {CONVERGE:.0f} s "
        "(the joiner never received the swarm roster)")

    print("oracle: node2 held node3's membership and linked node3 by SwarmState "
          f"sync alone; node3 claimed by User {user_id[:8]}… and linked to node1 "
          "and node2")


asyncio.run(main())
