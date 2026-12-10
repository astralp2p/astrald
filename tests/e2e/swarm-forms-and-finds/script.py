#!/usr/bin/env python3
"""Driver: node2 and the reflector join node1's swarm across a LAN, a second subnet and a container bridge.

node1 and node2 share the 10.77 LAN, and node2 holds Docker's default bridge
address (add-bridge). move-subnet moves the reflector to 10.78.0.<octet>, a
subnet no other node holds, on the same segment.

1. Waits until the reflector holds its 10.78.0 address.
2. Claims node1 with `user.bootstrap` and generated words. Just before
   node2's join it records the links node1 and node2 share. node2's join
   starts the clock.
3. node2 joins through node1 while the User answers on node1
   (lib.swarm.admit). Nothing gives either an endpoint. Polls node1's and
   node2's links every POLL s, at most LINK_WAIT s from the join's end,
   until they share a link.
4. On the reflector, with its own token: `nodes.add_endpoint(node1, <node1's
   LAN endpoint>)`; then the reflector joins through node1 the same way.
   Polls at most LINK_WAIT s from that join's end until the reflector shares
   a link with node1 and with node2. Nothing gives the reflector node2's
   endpoint.
5. Reads, on every node, the endpoints it resolves for each of the three,
   its links with both ends, and `user.swarm_status` until it lists the
   three with the other two linked, at most STATUS_WAIT s.

why no endpoint for node2: user.join finds a carrier on a shared local
network through nearby (astral-docs protocols/user/ops/user.join.md).

why node1's endpoint for the reflector: the reflector shares no local network
with a member, so its join needs a route to node1, and an endpoint the node
resolves is one (protocols/user/ops/user.join.md). Nothing gives node1 the
reflector's endpoint: the join's link is the reflector's own dial.

The driver acts and judges nothing. It records the `forms_and_finds` fact,
times in seconds since the start of node2's join, on the host's clock.
"""
import asyncio
import time
from pathlib import Path

import astral
from astral.errors import AstralError

from lib import addrmove, claim
from lib.sessionio import load, write_facts
from lib.swarm import admit

ROLES = ("node1", "node2", "reflector")
POLL = 2.0
# why: past the move's --in, the op's verifier and the session open
MOVE_MARGIN = 90.0
# why: past the oracle's 60 s bound for the reflector's link to node2, so a
# late link is recorded rather than missed
LINK_WAIT = 90.0
STATUS_WAIT = 30.0


def text(e) -> str | None:
    return None if e is None else f"{e.network()}:{e.address()}"


def session(node: dict):
    return astral.connect(node["endpoint"], token=node["token"])


async def links_of(node: dict) -> list:
    """node's links, with both endpoints."""
    async with await session(node) as c:
        infos = await c.nodes.links(experimental=True)
    return [{"id": str(i.id), "remote": str(i.remote_identity), "network": str(i.network),
             "outbound": bool(i.outbound), "local_endpoint": text(i.local_endpoint),
             "remote_endpoint": text(i.remote_endpoint)} for i in infos]


async def shared(a: dict, b: dict) -> list:
    """The ids of the links a and b both list to each other."""
    ia = {r["id"] for r in await links_of(a) if r["remote"] == b["identity"]}
    ib = {r["id"] for r in await links_of(b) if r["remote"] == a["identity"]}
    return sorted(ia & ib)


async def wait_reflector(r: dict, target: str, deadline: float) -> dict:
    """The reflector's addresses once it holds target, or at deadline (monotonic)."""
    async with await session(r) as c:
        while True:
            addrs = await addrmove.ask(addrmove.local_ips(c), [])
            if target in addrs or time.monotonic() >= deadline:
                return {"addrs": addrs, "moved": target in addrs}
            await asyncio.sleep(1.0)


async def wait_shared(pairs: list, nodes: dict, clock, deadline: float) -> dict:
    """{"a-b": time} each pair first shared a link, polled every POLL s until all did or deadline."""
    at = {f"{a}-{b}": None for a, b in pairs}
    while True:
        for a, b in pairs:
            key = f"{a}-{b}"
            if at[key] is None and await shared(nodes[a], nodes[b]):
                at[key] = clock()
        if all(v is not None for v in at.values()) or clock() >= deadline:
            return at
        await asyncio.sleep(POLL)


async def join(carrier: dict, joiner: dict, user_token: str, clock) -> dict:
    """joiner joins through carrier while the User answers there: the
    membership's issuer and subject, and when the join ended."""
    contract = (await admit(carrier, joiner, user_token))["Contract"]
    return {"issuer": contract["Issuer"], "subject": contract["Subject"], "at": clock()}


async def rows_of(node: dict, ids: dict) -> dict:
    """{role: endpoints node resolves for that role's identity}."""
    out = {}
    async with await session(node) as c:
        for role, identity in ids.items():
            try:
                eps = await c.nodes.resolve_endpoints(identity, experimental=True)
                out[role] = sorted(text(e.endpoint) for e in eps)
            except AstralError as e:
                out[role] = {"error": f"{type(e).__name__}: {e}"}
    return out


async def status_of(node: dict, ids: dict) -> list:
    """node's user.swarm_status once it lists the three, the other two linked, or at STATUS_WAIT."""
    deadline = time.monotonic() + STATUS_WAIT
    async with await session(node) as c:
        while True:
            rows = [{"identity": str(m.identity), "linked": bool(m.linked)}
                    for m in await c.user.swarm_status() if m.identity is not None]
            others = [m for m in rows if m["identity"] != node["identity"]]
            full = {m["identity"] for m in rows} == set(ids.values())
            if (full and all(m["linked"] for m in others)) or time.monotonic() >= deadline:
                return rows
            await asyncio.sleep(1.0)


async def observe(nodes: dict) -> dict:
    ids = {k: nodes[k]["identity"] for k in ROLES}
    return {"endpoints": {k: await rows_of(nodes[k], ids) for k in ROLES},
            "links": {k: await links_of(nodes[k]) for k in ROLES},
            "swarm": {k: await status_of(nodes[k], ids) for k in ROLES}}


async def form(nodes: dict) -> dict:
    """Steps 2 to 4: node1's claim, node2's join, the reflector's join."""
    n1, n2, r = (nodes[k] for k in ROLES)
    async with await session(n1) as c:
        first = await claim.bootstrap(c)
    # why before node2's join: the join dials node1, so the pair shares a link
    # before the join returns
    before = await shared(n1, n2)
    t0 = time.monotonic()
    clock = lambda: round(time.monotonic() - t0, 2)  # noqa: E731
    joins = {"node2": await join(n1, n2, first["Token"], clock)}
    lan = await wait_shared([("node1", "node2")], nodes, clock, joins["node2"]["at"] + LINK_WAIT)
    async with await session(r) as c:
        await c.nodes.add_endpoint(n1["identity"], n1["lan_endpoint"], experimental=True)
    joins["reflector"] = await join(n1, r, first["Token"], clock)
    found = await wait_shared([("reflector", "node1"), ("reflector", "node2")], nodes,
                              clock, joins["reflector"]["at"] + LINK_WAIT)
    return {"user": first["Identity"], "before": before, "join": joins, "lan": lan,
            "found": found}


async def main():
    nodes = load()["nodes"]
    move = addrmove.move_args(Path(__file__).parent)
    target = addrmove.targets(nodes["reflector"], move)[-1]
    moved = await wait_reflector(nodes["reflector"], target,
                                 time.monotonic() + move["in"] + MOVE_MARGIN)
    fact = await form(nodes)
    fact.update(await observe(nodes))
    fact.update(target=target, moved=moved)
    write_facts({"forms_and_finds": fact})
    print(f"driver: reflector at {moved}; joins {fact['join']}; node1-node2 linked "
          f"{fact['lan']}; found {fact['found']}")


asyncio.run(main())
