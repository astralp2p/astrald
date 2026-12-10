#!/usr/bin/env python3
"""Driver: the first User asks node1 to adopt acn-b2, a node User B owns.

node1 and acn-b2 learn each other's endpoint, as adopt-node does, so the node
can be reached. The first User then calls user.adopt on node1 for acn-b2
(lib.swarm.adopt). The outcome, the refusal or the contract that came back, as
text, is the `acn_adopt_outcome` fact; the oracle judges it and the nodes' own
state.
"""
import asyncio

from astral.errors import AstralError

from lib.sessionio import load, write_facts
from lib.swarm import adopt, link


async def main():
    doc = load()
    n1, b2 = doc["nodes"]["node1"], doc["nodes"]["acn-b2"]
    user_token = doc["facts"]["user_token"]

    await link(n1, b2)
    try:
        signed = await adopt(n1, user_token, b2, timeout=60.0)
    except AstralError as e:
        outcome = f"refused: {type(e).__name__}: {e}"
    else:
        outcome = f"answered: contract issued by {signed['Contract']['Issuer']}"

    write_facts({"acn_adopt_outcome": outcome})
    print(f"driver: the first User's adoption of acn-b2: {outcome}")


asyncio.run(main())
