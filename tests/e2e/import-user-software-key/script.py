#!/usr/bin/env python3
"""Driver: make node1 a User node from an EXISTING mnemonic.

The alternative path to bootstrap-user-software-key: the same claim, but the
key comes from the fixed BIP-39 mnemonic below instead of fresh entropy. One
user.bootstrap call derives the key from the words, stores it, signs the claim
contract and activates it, and answers the User and a token for it. The
mnemonic is the one the netsim import-user-software-key prompt carries
verbatim, so both drivers derive the same User.

This test saves no state — a second producer of one-node would silently
shadow bootstrap's, so it is a terminal alternative path (migration plan,
open decision 3).
"""
import asyncio

import astral

from lib.claim import bootstrap
from lib.sessionio import load, write_facts

MNEMONIC = ("horse soldier imitate stool square buyer verb party enjoy "
            "result jazz rabbit trigger file benefit cloth term change")


async def main():
    n1 = load()["nodes"]["node1"]
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        claim = await bootstrap(c, MNEMONIC)

    write_facts({"import_user_id": claim["Identity"], "import_user_token": claim["Token"]})
    print(f"driver: user {claim['Identity'][:16]}… imported from the mnemonic, "
          "contract active")


asyncio.run(main())
