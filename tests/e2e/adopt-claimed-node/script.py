#!/usr/bin/env python3
"""Driver: acn-b2, a node User B owns, asks the first User's swarm to take it in.

node1 and acn-b2 learn each other's endpoint, as adopt-node does, so the node
can be reached. acn-b2 then calls user.join through node1 while the first User
answers on node1 (lib.swarm.admit). The outcome, the refusal or the contract
that came back, as text, is the `acn_adopt_outcome` fact; the oracle judges it
and the nodes' own state.

why the fact keeps its name: the operator of prompt.md writes it too, and its
footer asks for exactly the fact the manifest declares.
"""
import asyncio

from astral.errors import AstralError

from lib.sessionio import load, write_facts
from lib.swarm import admit, link


async def main():
    doc = load()
    n1, b2 = doc["nodes"]["node1"], doc["nodes"]["acn-b2"]
    user_token = doc["facts"]["user_token"]

    await link(n1, b2)
    try:
        signed = await admit(n1, b2, user_token, timeout=60.0)
    except AstralError as e:
        outcome = f"refused: {type(e).__name__}: {e}"
    else:
        outcome = f"answered: contract issued by {signed['Contract']['Issuer']}"

    write_facts({"acn_adopt_outcome": outcome})
    print(f"driver: acn-b2's join of the first User's swarm: {outcome}")


asyncio.run(main())
