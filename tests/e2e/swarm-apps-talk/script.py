#!/usr/bin/env python3
"""Driver: four mesh apps started together on four siblings find each other
and call each reported provider once, over tcp, then again over kcp alone.

Phase `tcp`: a mesh app (tests/e2e/internal/meshapp, lib/meshapps.py) starts
on each node in one pass, service `f1-tcp`, `period=0`: each app advertises
the service, follows it with reach=swarm and calls each provider the follow
reports exactly once. The driver waits at most 60 s until every app finished
a first call to each of the three remote providers, keeps the states and the
call logs, and stops the apps.

Phase `kcp`: the driver first registers four fresh apps and has each granted
its discovery clause for service `f1-kcp`, while the links are still tcp;
lib/kcponly.py then turns tcp dial and listen off on every node, gives each
node the others' kcp rows, closes every link that is not kcp and links each
pair over kcp. Then the four apps start as the registered apps: fresh app
identities, so fresh contracts, and the clause each asks for is answered by
the host's live chain at once.

why the registration and the grant before the join: a Member's apphost.register
and request_contract end with node1's approval, which reaches them through
the swarm-state sync. Right after the kcp join that sync's follows are
rejected (code 7) while the links settle, and a registration there did not
finish within the phase.

The driver records the `swarm_apps_talk` fact: {tcp, kcp_join, kcp}, each
phase {starts, complete, states, calls, links_start, links_end,
tcp_settings}. It judges nothing.
"""
import asyncio
import time
from contextlib import AsyncExitStack

import astral

from lib import clauses, kcponly, linkview, meshapps
from lib.sessionio import load, write_facts

NAMES = ["node1", "node2", "node3", "node4"]
# why: the oracle's discovery-to-first-call bound is 10 s per pair; 60 s
# leaves room for a slow follow and still ends a phase that never completes
FIRST_CALLS = 60.0
POLL = 0.5


def all_first(states: dict) -> bool:
    """Whether every app finished a first call to each remote provider."""
    if any(not s.get("app") for s in states.values()):
        return False
    return all(f is not None for f in meshapps.first_calls(states, NAMES).values())


async def links(clients: dict) -> dict:
    return {n: await linkview.links(c) for n, c in clients.items()}


async def prepare(prefix: str, nodes: dict, user_token: str) -> dict:
    """Four fresh apps, one per node, each registered and granted discovery of
    service `prefix`; {name: astral-py AccessToken}.

    The User answers on node1. The apps then hold a live chain that
    `apphost.request_contract` answers at once, and the Members' hosted identity
    contracts are synced.
    """
    tokens = await meshapps.register(nodes, NAMES)
    unsynced = await meshapps.wait_synced(nodes, NAMES, {n: str(t.identity) for n, t in tokens.items()})
    if unsynced:
        raise SystemExit(f"driver: nodes that held no hosted identity contract of a remote app within "
                         f"30 s: {[f'{c}->{p}' for c, p in unsynced]}")
    node1 = nodes["node1"]["endpoint"]
    await asyncio.gather(*(
        clauses.grant(nodes[n]["endpoint"], tokens[n].token, str(tokens[n].identity), user_token,
                      [clauses.discovery_clause(prefix)], key_endpoint=node1)
        for n in NAMES))
    return tokens


async def phase(prefix: str, nodes: dict, clients: dict, user_token: str, tokens=None) -> dict:
    """One phase: the four apps start together, each asks its host for
    discovery of the service while the User answers on node1, and they call each
    other once. `tokens` are apps `prepare` registered; without them each app
    registers itself."""
    out = {"links_start": await links(clients),
           "tcp_settings": {n: await kcponly.tcp_settings(c) for n, c in clients.items()}}
    meshapps.spawn(prefix, nodes, NAMES, service=prefix, period=0, user_token=user_token,
                   app_tokens={n: t.token for n, t in tokens.items()} if tokens else None)
    try:
        deadline = time.monotonic() + FIRST_CALLS
        while not all_first(meshapps.states(prefix, NAMES)) and time.monotonic() < deadline:
            await asyncio.sleep(POLL)
    finally:
        meshapps.stop(prefix, NAMES)
    out["states"] = meshapps.states(prefix, NAMES)
    out["calls"] = {n: meshapps.calls(prefix, n) for n in NAMES}
    out["complete"] = all_first(out["states"])
    out["starts"] = {n: s.get("started_at") for n, s in out["states"].items()}
    out["links_end"] = await links(clients)
    return out


async def main():
    doc = load()
    nodes, user_token = doc["nodes"], doc["facts"]["user_token"]
    facts = {}
    async with AsyncExitStack() as stack:
        clients = {n: await stack.enter_async_context(
            await astral.connect(nodes[n]["endpoint"], token=nodes[n]["token"]))
            for n in NAMES}
        facts["tcp"] = await phase("f1-tcp", nodes, clients, user_token)
        tokens = await prepare("f1-kcp", nodes, user_token)
        facts["kcp_join"] = await kcponly.apply(nodes, NAMES)
        facts["kcp"] = await phase("f1-kcp", nodes, clients, user_token, tokens)
    write_facts({"swarm_apps_talk": facts})
    for name in ("tcp", "kcp"):
        firsts = meshapps.first_calls(facts[name]["states"], NAMES).values()
        ok = sum(1 for f in firsts if f and f["outcome"] == "ok")
        print(f"driver: phase {name}: {ok} of 12 first calls ok")
    print(f"driver: kcp join settled {facts['kcp_join']['settled']}")


asyncio.run(main())
