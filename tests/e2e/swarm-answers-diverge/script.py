#!/usr/bin/env python3
"""Driver: node1's User admits node3 with the manage_swarm power, then node2
files a request that node1 approves and node3 declines.

Python links and admits, as swarm-roster-sync does for its node3, with the
power of node3 as the one difference. The Go program in driver/ does the rest: it
registers an app on node2, finds the request that files, has node1 approve it
and node3 decline it through user.answer_request, and prints the IDs of the
request and the Decline.
"""
import asyncio
import time

import astral

from lib import godriver
from lib.sessionio import load, write_facts
from lib.swarm import admit

NAME = "swarm-answers-diverge"
POWERS = "manage_swarm"
CONVERGE = 30.0
POLL = 1.0


async def await_whole(nodes: dict) -> None:
    """Wait until each node lists the three as members and links the other two."""
    roster = {n["identity"] for n in nodes.values()}
    for name, node in nodes.items():
        async with await astral.connect(node["endpoint"],
                                        token=node["token"]) as c:
            deadline = time.monotonic() + CONVERGE
            while True:
                members = [m for m in await c.user.swarm_status()
                           if m.identity is not None]
                known = {str(m.identity) for m in members}
                linked = {str(m.identity) for m in members if m.linked}
                if known == roster and linked == roster - {node["identity"]}:
                    break
                assert time.monotonic() < deadline, (
                    f"{name} lists {sorted(known)} and links {sorted(linked)}; "
                    f"want the three nodes and the other two linked")
                await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes = {n: doc["nodes"][n] for n in ("node1", "node2", "node3")}
    n1, n3 = nodes["node1"], nodes["node3"]

    # node1 <-> node3 only; node2 learns node3 from the roster sync
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        await c.nodes.add_endpoint(n3["identity"], n3["lan_endpoint"],
                                   experimental=True)
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        await c.nodes.add_endpoint(n1["identity"], n1["lan_endpoint"],
                                   experimental=True)
    await admit(n1, n3, doc["facts"]["user_token"], powers=POWERS)
    await await_whole(nodes)
    print("driver: node3 admitted with manage_swarm; the three nodes are linked")


asyncio.run(main())
write_facts(godriver.drive(NAME))
print("driver: node2 registered an app; node1 approved and node3 declined its request")
