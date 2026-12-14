#!/usr/bin/env python3
"""Driver: a token-less registration on node2, a Member whose
register_self_approve is off.

The driver acts and judges nothing. It registers an app on node2 with a nonce
and records the nonce and the token in the `register_privileged` fact; the
oracle judges who approved.

why node2: adopt-node admits node2 as a Member, so node2 has no power to
approve its own registration while the switch is off, and node1, the User's
ManageSwarm node, is linked to it.
"""
import asyncio
import secrets

import astral

from lib.registration import register
from lib.sessionio import load, write_facts

NAME = "app-register-privileged-approves"
# why a minute: the request reaches node1 and node1's Approval returns by the
# swarm state sync; a client's default is 60 s too
DEADLINE = 60


async def main():
    n2 = load()["nodes"]["node2"]
    nonce = secrets.token_hex(16)
    async with await astral.connect(n2["endpoint"]) as c:      # no token
        token = await register(c, NAME, nonce, timeout=DEADLINE)

    write_facts({"register_privileged": {
        "name": NAME, "nonce": nonce,
        "identity": token["Identity"], "token": token["Token"]}})
    print(f"driver: node2 registered {token['Identity']}")


asyncio.run(main())
