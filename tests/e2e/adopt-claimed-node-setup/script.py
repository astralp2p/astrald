#!/usr/bin/env python3
"""Driver: a second User, B, claims acn-b1, and acn-b2 joins B's swarm.

The setup of adopt-claimed-node, beside the first User's swarm (node1 and
node2 after adopt-node). One user.bootstrap with generate=true makes B on
acn-b1, the way bootstrap-user-software-key makes the first User on node1.
acn-b1 and acn-b2 learn each other's endpoint, acn-b2 joins through acn-b1 and
B answers there (lib.swarm.admit). The driver records B's identity and token,
and the id of the membership contract acn-b2 holds, for the oracle of
adopt-claimed-node to compare against.
"""
import asyncio

import astral

from lib import claim
from lib.sessionio import load, write_facts
from lib.swarm import admit, link


async def main():
    doc = load()
    b1, b2 = doc["nodes"]["acn-b1"], doc["nodes"]["acn-b2"]

    async with await astral.connect(b1["endpoint"], token=b1["token"]) as c:
        made = await claim.bootstrap(c)
    user_id, user_token = made["Identity"], made["Token"]

    await link(b1, b2)
    await admit(b1, b2, user_token)

    async with await astral.connect(b2["endpoint"], token=b2["token"]) as c:
        contract_id = str((await c.user.info()).contract_id)

    write_facts({"acn_user_id": user_id, "acn_user_token": user_token,
                 "acn_contract_id": contract_id})
    print(f"driver: User B {user_id[:16]}… claimed acn-b1; acn-b2 joined its swarm")


asyncio.run(main())
