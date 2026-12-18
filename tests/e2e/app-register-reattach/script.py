#!/usr/bin/env python3
"""Driver: five token-less registrations on node1 under one name, two of them
with one nonce.

The driver acts and judges nothing. node1's register_auto_approve is on, as
the harness turns it on, so it approves each registration it files. The driver registers with
nonce A, again with nonce A, with nonce B, and twice with no nonce, and records
each call's nonce and the token it was answered in the `register_reattach`
fact; the oracle judges.

why without a token: an app registers before it holds a credential, and the
E2E gate admits apphost.register to a session without one.
why random nonces: a nonce is the registrant's secret, and node1 compares its
hash with every open request node1 filed.
"""
import asyncio
import secrets

import astral

from lib.registration import register
from lib.sessionio import load, write_facts

NAME = "app-register-reattach"
# why a deadline: node1 approves its own request at once, and a client's
# default is 60 s
DEADLINE = 30


async def main():
    n1 = load()["nodes"]["node1"]
    a, b = secrets.token_hex(16), secrets.token_hex(16)
    nonces = {"first": a, "again": a, "other": b, "bare": None, "bare_again": None}

    tokens = {}
    async with await astral.connect(n1["endpoint"]) as c:      # no token
        for call, nonce in nonces.items():
            token = await register(c, NAME, nonce, timeout=DEADLINE)
            tokens[call] = {"identity": token["Identity"], "token": token["Token"]}

    write_facts({"register_reattach": {"name": NAME, "nonces": nonces,
                                       "tokens": tokens}})
    for call, t in tokens.items():
        print(f"driver: {call}: {t['identity']}")


asyncio.run(main())
