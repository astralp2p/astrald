#!/usr/bin/env python3
"""While node3 is stopped: the User expels node3 on node1.

node1 adds the ban to its SwarmState, and its push of the ban to node3 fails,
since node3 is down. node2 pulls the ban from node1's SwarmState; the script
waits until node2's SwarmState holds node1's entry, so node2 holds the ban
before node3 comes back.
"""
import asyncio
import time

import astral

from lib.sessionio import load
from lib.swarmstate import expulsions

CONVERGE = 30.0    # node2 pulls an entry of a linked member as it is added
POLL = 0.5


async def bans_of(node: dict, token: str, subject: str) -> dict:
    """The expulsions of subject in node's SwarmState: entry ID -> issuer."""
    async with await astral.connect(node["endpoint"], token=token) as c:
        return {i: e["Issuer"] for i, e in (await expulsions(c)).items()
                if e["Subject"] == subject}


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    id3 = doc["nodes"]["node3"]["identity"]
    user_token = doc["facts"]["user_token"]

    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        signed = await c.user.expel(id3)
    assert str(signed.expulsion.subject) == id3, (
        f"node1 expelled {signed.expulsion.subject}; want node3 {id3}")

    on1 = await bans_of(n1, user_token, id3)
    assert len(on1) == 1, (
        f"node1's SwarmState holds the expulsions {on1} of node3; want one")
    (entry,) = on1

    deadline = time.monotonic() + CONVERGE
    while entry not in await bans_of(n2, n2["token"], id3):
        assert time.monotonic() < deadline, (
            f"node2's SwarmState does not hold node1's ban {entry} of node3 "
            f"within {CONVERGE:.0f} s")
        await asyncio.sleep(POLL)
    print(f"while_down: the User expelled node3 on node1 while node3 was "
          f"down; node2 holds the ban {entry[:16]}… in SwarmState")


asyncio.run(main())
