#!/usr/bin/env python3
"""Oracle: refused joins answer cleanly, a declined join stays open, and the swarm is untouched.

From the driver's recorded answers (facts) and the oracle's own live reads:

- `user.join` for an unknown name answers `unknown identity`; for the zero
  identity, by name and by its 66 zeros, `zero identity`; for the node itself
  `cannot join self`; and node2, already a member, is refused `node already
  claimed`, before the op asks node1 (OpJoin, admitJoin);
- `ar-joiner` joined through node1 and the User declined its request: node1
  lists exactly one join request of it, the one the decline names, still
  open, and holds the Decline the User's answer returned. A Decline moves
  neither the request nor the call, so the join did not end and `ar-joiner`
  is not claimed. The hour a request stays answerable
  (user.RequestTimeout) is out of reach of a test; the unit tests of
  mod/user hold the expiry;
- the roster node1 reads (as the User) and the roster node2 reads (with its
  token) hold exactly the identities they held before, and still list both
  nodes;
- each node's active contract is the same object it was: the contract node2
  holds as node1 reads it, and the one node1 holds as node2 reads it.
"""
import asyncio

import astral
from astral.objectid import object_id

from lib import joinreq
from lib.sessionio import load

EXPECT = {
    "unknown": "unknown identity",
    "zero_name": "zero identity",
    "zero_hex": "zero identity",
    "self": "cannot join self",
    "member": "node already claimed",
}


async def main():
    doc = load()
    n1, n2, fresh = (doc["nodes"][n] for n in ("node1", "node2", "ar-joiner"))
    f = doc["facts"]
    ids = {n1["identity"], n2["identity"]}

    for name, want in EXPECT.items():
        got = f["answers"][name]
        assert got["outcome"] == "refused" and got["message"] == want, (
            f"join {name}: want refusal {want!r}, got {got['outcome']} "
            f"{got['message']!r}")

    declined = f["declined"]
    assert "error" not in declined, f"the decline did not run: {declined['error']}"
    assert not declined["joined"], "ar-joiner joined although the User declined its request"

    before = f["roster_before"]
    assert ids <= set(before["node1"]) and ids <= set(before["node2"]), (
        f"before the attempts the swarm did not hold both nodes: {before}")

    async with await astral.connect(n1["endpoint"], token=f["user_token"]) as c:
        r1 = sorted(str(m.identity) for m in await c.user.swarm_status())
        requests = await joinreq.join_requests(c, fresh["identity"])
        request = declined["decline"]["Decline"]["RequestID"]
        holds = await joinreq.declines(c, request)
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        r2 = sorted(str(m.identity) for m in await c.user.swarm_status())
        k1 = str(object_id(await c.user.contract(target=n1["identity"])))
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        k2 = str(object_id(await c.user.contract(target=n2["identity"])))
    async with await astral.connect(fresh["endpoint"], token=fresh["token"]) as c:
        state = (await c.user.info()).state

    assert requests == [(request, joinreq.OPEN)], (
        f"node1 lists {requests} for ar-joiner, not the one open request the "
        f"decline names ({request})")
    assert len(holds) == 1, f"node1 holds {len(holds)} declines of the request, want one"
    assert state != "claimed", f"ar-joiner reads itself {state!r} after its request was declined"

    assert r1 == before["node1"], f"node1 roster changed: {before['node1']} -> {r1}"
    assert r2 == before["node2"], f"node2 roster changed: {before['node2']} -> {r2}"
    kb = f["contracts_before"]
    assert k1 == kb["node1"], f"node1's contract changed: {kb['node1']} -> {k1}"
    assert k2 == kb["node2"], f"node2's contract changed: {kb['node2']} -> {k2}"

    print("oracle: unknown, zero, self and member joins refused; the declined "
          f"request stays open ({state}); rosters and contracts unchanged")


asyncio.run(main())
