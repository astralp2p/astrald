#!/usr/bin/env python3
"""Driver: relay-contract-race's matrix over kcp alone: four siblings joined
by kcp links only, 12 first calls once sync delivered every provider's and
every consumer's hosted identity contract.

lib/kcponly.py turns tcp dial and listen off on every node, gives each node
the others' kcp rows, closes every link that is not kcp and links each pair
over kcp. The driver then starts two mesh apps on each node (lib/meshapps.py,
`period=0`, no follow):

- a provider (`m14p-<node>`), which registers, serves `hello` and advertises
  `m14`; once all four are ready, the driver registers a consumer app on each
  node with the node's token, and once `apphost.hosts` on every node names
  each remote provider's and each remote consumer's node,
- a consumer (`m14c-<node>`), which serves as the app the driver registered,
  and whose targets are the three remote providers; it calls each once.

It waits at most 30 s for the hosted identity contracts to reach every node, at most
60 s until every consumer finished a first call to each remote provider, and
stops the apps.

why the consumers' contracts too: a provider's node admits a call the
consumer's node relays only under the consumer's hosted identity contract
(topics/app-routing.md, Authorizing the relay). No step pushes a hosted identity
contract: sync alone delivers each one (Reach), and a consumer calls as soon
as it starts.

why two identities: the consumers call and the providers never do, so a
provider's served calls name the consumers alone.

The driver records the `apps_matrix_kcp` fact: {join, providers_ready,
unsynced, complete, providers, consumers, links_end}, where unsynced lists
each "<app>: c->p" for which node c held no hosted identity contract of the app on node
p in time, and providers and consumers are the apps' last states by node name.
It judges nothing.
"""
import asyncio
import time

import astral

from lib import kcponly, linkview, meshapps
from lib.sessionio import load, write_facts

SERVICE = "m14"
PROVIDERS = "m14p"
CONSUMERS = "m14c"
NAMES = ["node1", "node2", "node3", "node4"]
READY = 30.0
FIRST_CALLS = 60.0
POLL = 0.5


def first(consumers: dict, providers: dict, c: str, p: str) -> dict | None:
    """Consumer c's first finished call to the provider on p, or None."""
    peer = (consumers[c].get("providers") or {}).get(providers[p].get("app"))
    return (peer or {}).get("first")


def all_first(consumers: dict, providers: dict) -> bool:
    """Whether every consumer finished a first call to each remote provider."""
    if any(not s.get("app") for s in (*consumers.values(), *providers.values())):
        return False
    return all(first(consumers, providers, c, p) is not None for c, p in meshapps.pairs(NAMES))


async def until(done, timeout: float) -> bool:
    """Poll done() until it holds or timeout passes; whether it held."""
    deadline = time.monotonic() + timeout
    while not done():
        if time.monotonic() >= deadline:
            return False
        await asyncio.sleep(POLL)
    return True


async def unsynced(nodes: dict, prefix: str, app: dict) -> list:
    """Wait until every node holds each remote app's hosted identity contract; each
    "<app>: c->p" still missing."""
    return [f"{meshapps.app_name(prefix, p)}: {c}->{p}"
            for c, p in await meshapps.wait_synced(nodes, NAMES, app)]


async def start(nodes: dict, spawned: list) -> dict:
    """Start the providers, then, once all are ready and every node holds each
    remote provider's and each remote consumer's hosted identity contract, the
    consumers; {providers_ready, unsynced}. spawned gets each prefix started."""
    spawned.append(PROVIDERS)
    meshapps.spawn(PROVIDERS, nodes, NAMES, service=SERVICE, period=0, follow=False)
    ready = await until(lambda: all(meshapps.ready(s) for s in
                                    meshapps.states(PROVIDERS, NAMES).values()), READY)
    if not ready:
        return {"providers_ready": False, "unsynced": []}
    app = meshapps.ids(meshapps.states(PROVIDERS, NAMES))
    tokens = await meshapps.register(nodes, NAMES)
    consumer = {n: str(t.identity) for n, t in tokens.items()}
    missing = await unsynced(nodes, PROVIDERS, app) + await unsynced(nodes, CONSUMERS, consumer)
    if not missing:
        targets = {c: [app[p] for p in NAMES if p != c] for c in NAMES}
        spawned.append(CONSUMERS)
        meshapps.spawn(CONSUMERS, nodes, NAMES, service=SERVICE, period=0, follow=False,
                       targets=targets, app_tokens={n: t.token for n, t in tokens.items()})
    return {"providers_ready": True, "unsynced": missing}


async def run_apps(nodes: dict) -> dict:
    """The apps' run."""
    spawned = []
    try:
        started = await start(nodes, spawned)
        if CONSUMERS in spawned:
            await until(lambda: all_first(meshapps.states(CONSUMERS, NAMES),
                                          meshapps.states(PROVIDERS, NAMES)), FIRST_CALLS)
    finally:
        for prefix in reversed(spawned):
            meshapps.stop(prefix, NAMES)
    providers = meshapps.states(PROVIDERS, NAMES)
    consumers = meshapps.states(CONSUMERS, NAMES)
    return {**started, "providers": providers, "consumers": consumers,
            "complete": all_first(consumers, providers)}


async def links_now(nodes: dict) -> dict:
    out = {}
    for n in NAMES:
        async with await astral.connect(nodes[n]["endpoint"], token=nodes[n]["token"]) as c:
            out[n] = await linkview.links(c)
    return out


async def main():
    nodes = load()["nodes"]
    facts = {"join": await kcponly.apply(nodes, NAMES)}
    facts.update(await run_apps(nodes))
    facts["links_end"] = await links_now(nodes)
    write_facts({"apps_matrix_kcp": facts})
    firsts = [first(facts["consumers"], facts["providers"], c, p) if facts["complete"] else None
              for c, p in meshapps.pairs(NAMES)]
    ok = sum(1 for f in firsts if f and f["outcome"] == "ok")
    print(f"driver: kcp join settled {facts['join']['settled']}; "
          f"providers ready {facts['providers_ready']}; hosted identity contracts not synced "
          f"{facts['unsynced']}; {ok} of 12 first calls ok")


asyncio.run(main())
