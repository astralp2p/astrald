#!/usr/bin/env python3
"""Driver: node1, as itself, reads the peer's object over astral.

Port of the netsim read-remote-object flow. The read is issued with node1's
own token: node1 holds the claim, a Privileged membership, and node2 shows its
objects to Trusted and Privileged siblings. An anonymous query keeps no network
zone and would never route to the peer.

why not as the User: no node relays with the User as caller (astrald, the tier
matrix), so node2 rejects a query node1 sends on the User's behalf.
"""
import asyncio

import astral

from lib.sessionio import as_bytes, load, write_facts


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    object_id = doc["facts"]["peer_object_id"]

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        got = await c.objects.load(object_id, target=n2["identity"])

    read = len(as_bytes(got))
    write_facts({"remote_read_bytes": read})
    print(f"driver: read {read} B of {object_id[:16]}… from node2")


asyncio.run(main())
