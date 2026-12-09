#!/usr/bin/env python3
"""Driver: create a software User key on node1 and activate its node contract.

One user.bootstrap call with generate=true: the node generates the words,
derives the User's key, signs the claim contract as the User and as itself,
stores the key and activates the contract, and answers the User's identity,
the words and a token for the User. The driver keeps the identity and the
token.

why jsonops: the op's JSON form is the node's own, and a read of the answer
needs no astral-py codec; bootstrap-user-op and bootstrap-passphrase read it
the same way.
"""
import asyncio

import astral

from lib import jsonops
from lib.sessionio import load, write_facts


async def main():
    n1 = load()["nodes"]["node1"]
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        claim = await jsonops.value(c, "user.bootstrap?generate=true&out=json")

    write_facts({"user_id": claim["Identity"], "user_token": claim["Token"]})
    print(f"driver: user {claim['Identity'][:16]}… bootstrapped, contract active")


asyncio.run(main())
