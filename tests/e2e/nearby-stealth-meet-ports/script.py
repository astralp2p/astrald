#!/usr/bin/env python3
"""Driver: claim node1, let node2 join it, then wait for both to link and to hold each other's stealth status.

The driver acts and judges nothing. node1 listens on tcp 1800 and kcp 1810,
node2 on tcp 1801 and kcp 1811 (test.toml), so no transport of either
listens on a default port. The driver claims node1 with generated words, and
node2 calls user.join through node1 while the User answers on node1
(lib.swarm.admit); both then broadcast Stealth. It records both nodes' links
to each other just before node2's join, then polls both nodes until each
lists one link to the other under the same id and holds a stealth status of
the other, for up to WAIT seconds from node2's join. It then records the
nearby entries, the stored modes, the endpoints each node resolves for the
other, and the links.

why no scan, no endpoint and no alias: what is under test is that the
periodic stealth status alone carries the ports, sealed under the node
identity, to a sibling that recognises the node (mod/nearby/src/verify.go),
and that a node dials them: node2's join finds node1 through nearby
(astral-docs protocols/user/ops/user.join.md).

why wait for each node's stealth status: node2 may still hold node1's Visible
status from before node1's claim, which carries the ports plain and makes
the unowned node2 drop node1's Stealth statuses (astral-docs
protocols/nearby/README.md, status processing steps 4 and 7). node2
recognises node1 at node1's next periodic status after the join, at most
95 s later (mod/nearby/src/send.go); node1 recognises node2 at the status
node2 sends when its user changes.
"""
import asyncio
import time
import tomllib
from pathlib import Path

import astral
from astral.errors import AstralError

from lib import claim, linkview, nearby
from lib.sessionio import load, write_facts
from lib.swarm import admit

# why: two status intervals of at most 95 s each, and margin to see a status
# that comes late; the oracle holds the wait to its own bound
WAIT = 240.0
POLL = 2.0
CONFIG = tomllib.loads((Path(__file__).parent / "test.toml").read_text())["config"]


def endpoint(e) -> str | None:
    return None if e is None else f"{e.network()}:{e.address()}"


async def links_to(node: dict, peer: str) -> list:
    """node's links to peer as linkview rows, with both endpoints."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        infos = await c.nodes.links(experimental=True)
    return [{**linkview.row(i), "local_endpoint": endpoint(i.local_endpoint),
             "remote_endpoint": endpoint(i.remote_endpoint)}
            for i in infos if str(i.remote_identity) == peer]


def shared(a: list, b: list) -> bool:
    """Whether two nodes' rows to each other hold one link under one id."""
    return bool({r["id"] for r in a} & {r["id"] for r in b})


async def stealth_of(node: dict, peer: str) -> bool:
    """Whether node holds a verified status of peer that carries a stealth hint."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        entry = nearby.of(await nearby.statuses(c), peer)
    return entry is not None and nearby.HINT in entry["types"]


async def resolve(node: dict, peer: str):
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        try:
            eps = await c.nodes.resolve_endpoints(peer, experimental=True)
        except AstralError as e:
            return {"error": f"{type(e).__name__}: {e}"}
    return sorted(f"{e.endpoint.network()}:{e.endpoint.address()}" for e in eps)


async def observe(nodes: dict, ids: dict) -> dict:
    """What each node holds of the other once the wait is over."""
    out = {"entries": {}, "modes": {}, "endpoints": {}}
    for k, other in (("node1", "node2"), ("node2", "node1")):
        async with await astral.connect(nodes[k]["endpoint"], token=nodes[k]["token"]) as c:
            out["entries"][k] = nearby.of(await nearby.statuses(c), ids[other])
            out["modes"][k] = await nearby.stored_mode(c)
        out["endpoints"][k] = await resolve(nodes[k], ids[other])
    return out


async def wait_link(n1: dict, n2: dict, ids: dict, t0: float) -> tuple:
    """(node1's rows, node2's rows, seconds since t0) once they share a link
    and each holds a stealth status of the other, or at WAIT."""
    while True:
        a = await links_to(n1, ids["node2"])
        b = await links_to(n2, ids["node1"])
        waited = time.monotonic() - t0
        met = (shared(a, b) and await stealth_of(n1, ids["node2"])
               and await stealth_of(n2, ids["node1"]))
        if met or waited >= WAIT:
            return a, b, round(waited, 1)
        await asyncio.sleep(POLL)


async def main():
    nodes = load()["nodes"]
    n1, n2 = nodes["node1"], nodes["node2"]
    ids = {k: nodes[k]["identity"] for k in ("node1", "node2")}

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        first = await claim.bootstrap(c)
    # why before node2's join: the join dials node1, so the pair shares a link
    # before the join returns
    before = {"node1": await links_to(n1, ids["node2"]),
              "node2": await links_to(n2, ids["node1"])}
    t0 = time.monotonic()
    contract = (await admit(n1, n2, first["Token"]))["Contract"]
    a, b, waited = await wait_link(n1, n2, ids, t0)
    seen = await observe(nodes, ids)

    write_facts({"nearby_ports_meet": {
        "user": first["Identity"],
        "joined": {"issuer": contract["Issuer"], "subject": contract["Subject"]},
        "ports": CONFIG, "before": before, "links": {"node1": a, "node2": b},
        "linked": shared(a, b), "waited": waited, **seen,
    }})
    print(f"driver: node2 joined node1 for {first['Identity'][:16]}…; "
          f"linked={shared(a, b)} after {waited:.0f}s")


asyncio.run(main())
