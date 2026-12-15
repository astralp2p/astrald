#!/usr/bin/env python3
"""Driver: node2, with its own token, stores a payload in its own repository.

Port of the netsim object-store flow, with the peer as the node written to. The
payload lands in node2's repository, where read-remote-peer reads it from node1.

why node2's own token and not node1's: StoreObjects admits the User and the node
itself and no sibling, and relaying as the User ends for every member, so node1
holds no credential that writes to node2. The write goes to the node that
stores it.
"""
import asyncio
from pathlib import Path

import astral

from lib.sessionio import load, write_facts

PAYLOAD = Path(__file__).resolve().parent / "payload.txt"


async def main():
    doc = load()
    n2 = doc["nodes"]["node2"]
    payload = PAYLOAD.read_bytes()

    # why: create + write + commit, not objects.store — store canonicalizes a
    # typed object and refuses raw bytes with "empty type".
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        async with c.objects.create() as w:
            await w.write(payload)
            object_id = str(await w.commit())

    write_facts({"peer_object_id": object_id})
    print(f"driver: node2 stored {len(payload)} B as {object_id[:16]}…")


asyncio.run(main())
