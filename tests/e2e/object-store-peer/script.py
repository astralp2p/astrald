#!/usr/bin/env python3
"""Driver: the User stores a payload ON the peer, node2, not on node1.

Port of the netsim object-store flow with --target node2. The User connects to
node2 directly, with a User token node2 mints, so the object lands in the
peer's repository.

why a direct connection and not a query routed through node1: no node relays
with the User as caller (astrald, the tier matrix), and StoreObjects admits
only the User and the node itself, so node1 cannot write on node2 as itself.
why node2 mints the User token: `user_token` authenticates on node1 only.
node2's own token holds AdminManageApps on node2 and mints a User token there.
"""
import asyncio
from pathlib import Path

import astral

from lib.sessionio import load, write_facts

PAYLOAD = Path(__file__).resolve().parent / "payload.txt"


async def main():
    doc = load()
    n2 = doc["nodes"]["node2"]
    user_id = doc["facts"]["user_id"]
    payload = PAYLOAD.read_bytes()

    # why: create + write + commit, not objects.store — store canonicalizes a
    # typed object and refuses raw bytes with "empty type".
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        user_on_node2 = (await c.apphost.create_token(user_id)).token

    async with await astral.connect(n2["endpoint"], token=user_on_node2) as c:
        async with c.objects.create() as w:
            await w.write(payload)
            object_id = str(await w.commit())

    write_facts({"peer_object_id": object_id})
    print(f"driver: stored {len(payload)} B on node2 as {object_id[:16]}…")


asyncio.run(main())
