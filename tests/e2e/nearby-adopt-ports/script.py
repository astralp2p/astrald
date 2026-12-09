#!/usr/bin/env python3
"""Driver: claim node1, which listens on tcp 1800, let the unowned node2 join it, and list node2's links to node1.

The driver acts and judges nothing. node1 listens on tcp 1800 and kcp 1810
(test.toml), so no transport of it listens on a default port. The driver
claims node1 for a User with generated words. Then node2 calls user.join
through node1 and the User answers the request on node1 (lib.swarm.admit).
It lists node2's links to node1 right after the join.

why no endpoint: what is under test is that nearby alone carries the join to a
node off the default ports. node1 broadcasts Stealth, so its status seals
its listen ports under its identity, and node2 opens them with the identity
the join names (mod/nearby/src/verify.go); node2 may instead still hold node1's
Visible status from before the claim, which carries the same ports plain.
Nothing here, and nothing in the lab, gives node2 an endpoint for node1.

why the links right after the join: node2 dials node1 for the join, and
node1 listens at the carried ports alone, so every link node2 dialed is one
nearby's ports reached.
"""
import asyncio

import astral
from astral.errors import AstralError

from lib import claim, linkview
from lib.sessionio import load, write_facts
from lib.swarm import admit


def failure(e: Exception) -> dict:
    return {"error": f"{type(e).__name__}: {e}"}


def endpoint(e) -> str | None:
    return None if e is None else f"{e.network()}:{e.address()}"


async def links_to(c, peer: str) -> list:
    """node's links to peer as linkview rows, with both endpoints."""
    return [{**linkview.row(i), "local_endpoint": endpoint(i.local_endpoint),
             "remote_endpoint": endpoint(i.remote_endpoint)}
            for i in await c.nodes.links(experimental=True)
            if str(i.remote_identity) == peer]


async def main():
    n = load()["nodes"]
    n1, n2 = n["node1"], n["node2"]

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        claimed = await claim.bootstrap(c)
    user = {"identity": claimed["Identity"], "token": claimed["Token"]}

    facts = {}
    try:
        signed = await admit(n1, n2, user["token"])
        facts["joined"] = {"issuer": signed["Contract"]["Issuer"],
                           "subject": signed["Contract"]["Subject"]}
    except (AstralError, TimeoutError) as e:
        facts["joined"] = failure(e)
    if "error" not in facts["joined"]:
        async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
            facts["links_after"] = await links_to(c, n1["identity"])

    write_facts({"nearby_ports_adopt": {"user": user, **facts}})
    print(f"driver: node1 claimed for {user['identity'][:16]}…; join answered {facts['joined']}")


asyncio.run(main())
