#!/usr/bin/env python3
"""Driver: node3 claims itself from the User's words and node1's User
introduces it, then node2 files a request that node1 approves and node3
declines.

Python links node1 and node3, reads the User's words on node1
(`user.mnemonic`), claims node3 with them (`user.bootstrap`), which gives it
a Membership, a ManageSwarmAction and a ManageUserDataAction contract the User
signed, and has the User on node1 introduce node3. The Go program in driver/
does the rest: it registers an app on node2, finds the request that files, has
node3 decline it through user.answer_request, and prints the IDs of both.

why a restore from the words and not a join: no op gives a member a
management contract after it joined (user.grant: pending operator decision),
so a claim is the one way node3 holds ManageSwarmAction. It also puts the
User's key on node3; the program acts as node3 with node3's own token.
"""
import asyncio
import time

import astral

from lib import godriver, jsonops
from lib.sessionio import load, write_facts
from lib.swarm import introduce

NAME = "swarm-answers-diverge"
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
    user_token = doc["facts"]["user_token"]
    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        words = (await jsonops.value(c, "user.mnemonic?out=json"))["Words"]
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        await c.user.bootstrap(words)
    await introduce(n1, user_token, n3["identity"])
    await await_whole(nodes)
    print("driver: node3 claimed from the User's words and introduced; the three nodes are linked")


asyncio.run(main())
write_facts(godriver.drive(NAME))
print("driver: node2 registered an app; node3 declined its request")
