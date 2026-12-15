#!/usr/bin/env python3
"""Driver: a node asks to join a swarm, nobody answers, and the client leaves.

`key` claims a User with generated words and holds the User's key. `carrier`
joins through `key` and the User answers. `joiner` then calls user.join through
`carrier`, a call that waits for the User, and leaves after DROP seconds. The
driver records the User, the User's token and the three identities.

why the User answers `carrier` in the driver: a swarm needs a member that is
not `key`, so the request of `joiner` travels to `key` through a sync.

why jsonops: astral-py has no binding for user.bootstrap or user.join, and the
ops' JSON form is the node's own (lib/joinreq.py).
"""
import asyncio
import sys
import time

import astral

from lib import joinreq, jsonops
from lib.sessionio import load, write_facts

# why a deadline: a join that nobody answers waits for an hour, and the
# client's own deadline is the only thing that ends it.
DEADLINE = 60
# why a drop this long: the carrier files the request and the joiner signs the
# proposal within a second; the rest is slack for a slow host.
DROP = 8
# why a window: a join reaches the other members asynchronously.
CONVERGE = 60.0
POLL = 1.0


async def link(x: dict, y: dict) -> None:
    """Each node learns the other's endpoint, with its own token."""
    for a, b in ((x, y), (y, x)):
        async with await astral.connect(a["endpoint"], token=a["token"]) as c:
            await c.nodes.add_endpoint(b["identity"], b["lan_endpoint"], experimental=True)


async def members(node: dict) -> set:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return {str(m.identity) for m in await c.user.swarm_status() if m.identity is not None}


async def converge(read, done):
    """Read until done holds or the window closes; answer the last read."""
    deadline = time.monotonic() + CONVERGE
    value = await read()
    while not done(value) and time.monotonic() < deadline:
        await asyncio.sleep(POLL)
        value = await read()
    return value


async def main():
    n = load()["nodes"]
    key, carrier, joiner = (n[k] for k in ("key", "carrier", "joiner"))

    async with await astral.connect(key["endpoint"], token=key["token"]) as c:
        claim = await jsonops.value(c, "user.bootstrap?generate=true&out=json")
    await link(key, carrier)
    await link(carrier, joiner)
    joined = await joinreq.admit(key, claim["Token"], carrier, DEADLINE, as_="user")
    if joined["Contract"]["Subject"] != carrier["identity"]:
        sys.exit(f"driver: carrier joined with a membership of {joined['Contract']['Subject']}")
    want = {key["identity"], carrier["identity"]}
    for node in (key, carrier):
        if not want <= await converge(lambda: members(node), lambda m: want <= m):
            sys.exit(f"driver: {node['identity']} never listed key and carrier as members")

    if await joinreq.join_until(joiner, carrier, DROP) is not None:
        sys.exit("driver: joiner joined although nobody answered its request")

    write_facts({"join_pending": {
        "user": claim["Identity"], "user_token": claim["Token"],
        "key": key["identity"], "carrier": carrier["identity"], "joiner": joiner["identity"]}})
    print(f"driver: {claim['Identity']} claimed on key; carrier joined; joiner "
          f"asked carrier to join and left after {DROP} s, unanswered")


asyncio.run(main())
