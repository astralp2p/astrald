#!/usr/bin/env python3
"""Driver: the User expels node3 on node1 while node1, node2 and node3 run in
the User's swarm.

node1 adds the ban to its SwarmState and pushes it to node3 alone; node2
pulls it from node1's SwarmState. The oracle judges by its own reads.
"""
import asyncio

import astral

from lib.sessionio import load, write_facts


async def main():
    doc = load()
    n1, id3 = doc["nodes"]["node1"], doc["nodes"]["node3"]["identity"]

    async with await astral.connect(n1["endpoint"],
                                    token=doc["facts"]["user_token"]) as c:
        signed = await c.user.expel(id3)
    expelled = str(signed.expulsion.subject)
    assert expelled == id3, f"node1 expelled {expelled}; want node3 {id3}"

    write_facts({"push_subject": {"expelled_id": expelled}})
    print(f"driver: the User expelled node3 {id3[:16]}… on node1")


asyncio.run(main())
