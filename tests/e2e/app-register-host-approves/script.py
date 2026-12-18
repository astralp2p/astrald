#!/usr/bin/env python3
"""Driver: a token-less registration on node2, a Member whose
register_auto_approve is on, as the harness turns it on.

The driver acts and judges nothing. It registers an app on node2 with a nonce
and records the nonce and the token in the `register_host_approves` fact; the
oracle judges who approved.

why node2: adopt-node admits node2 as a Member, and node1, the User's
Privileged node, is linked to it, so node1 holds node2's request and may
approve it, but must not on its own.
"""
import asyncio
import secrets

import astral

from lib.registration import register
from lib.sessionio import load, write_facts

NAME = "app-register-host-approves"
# why a minute: node2 approves its own request at once, and a client's
# default is 60 s too
DEADLINE = 60


async def main():
    n2 = load()["nodes"]["node2"]
    nonce = secrets.token_hex(16)
    async with await astral.connect(n2["endpoint"]) as c:      # no token
        token = await register(c, NAME, nonce, timeout=DEADLINE)

    write_facts({"register_host_approves": {
        "name": NAME, "nonce": nonce,
        "identity": token["Identity"], "token": token["Token"]}})
    print(f"driver: node2 registered {token['Identity']}")


asyncio.run(main())
