#!/usr/bin/env python3
"""Driver: the first step of the F3 churn chain spawns the `f3` mesh apps.

One app per node, node1-node4 (`lib/meshapps.py`: service `f3`, period 1 s,
`keep_removed`, so an app keeps calling a provider its follow removed). The
apps outlive this driver and serve every later step of the chain
(tests/README.md, Long-lived apps). The driver waits up to 60 s until all 12
pairs answer.

why the registration before the spawn: discovery shows a provider before the
consumer's node holds the provider's hosted identity contract, and a call made
then fails with route_not_found (2 of 12 first calls did, in a run that spawned
the apps unregistered). The request for a discovery clause that every app made
used to delay its follow past that sync; it is gone, so the driver registers
the four apps, waits until every node holds each remote app's hosted identity
contract, and then spawns them as the registered apps (as swarm-apps-talk).

It judges nothing and records the `churn_setup` fact: {apps: {node: app id},
pids: {node: pid}, registered_at, spawned_at, ready_at (null when the 12 pairs
did not answer within 60 s), missing}.
"""
import asyncio
import time

from lib import meshapps
from lib.sessionio import load, write_facts

NAMES = ["node1", "node2", "node3", "node4"]
PREFIX = "f3"
# why 60 s: the per-step recovery bound of the F3 flow (D11)
READY = 60.0


async def prepare(nodes: dict) -> dict:
    """Four fresh apps, one per node, each registered, with every node holding
    each remote app's hosted identity contract; {name: astral-py AccessToken}."""
    tokens = await meshapps.register(nodes, NAMES)
    unsynced = await meshapps.wait_synced(nodes, NAMES, {n: str(t.identity) for n, t in tokens.items()})
    if unsynced:
        raise SystemExit(f"driver: nodes that held no hosted identity contract of a remote app within "
                         f"30 s: {[f'{c}->{p}' for c, p in unsynced]}")
    return tokens


doc = load()
nodes = doc["nodes"]
meshapps.binary()
registered_at = time.time()
tokens = asyncio.run(prepare(nodes))
spawned_at = time.time()
meshapps.spawn(PREFIX, nodes, NAMES, service=PREFIX, period=1.0, keep_removed=True,
               user_token=doc["facts"]["user_token"],
               app_tokens={n: t.token for n, t in tokens.items()})
states = meshapps.wait_ready(PREFIX, NAMES)
ready_at, missing = meshapps.wait_answering(PREFIX, NAMES, since=spawned_at, timeout=READY)
write_facts({"churn_setup": {
    "apps": meshapps.ids(states),
    "pids": {n: s["pid"] for n, s in states.items()},
    "registered_at": registered_at, "spawned_at": spawned_at, "ready_at": ready_at,
    "missing": [f"{c}->{p}" for c, p in missing]}})
print(f"driver: the four apps synced {spawned_at - registered_at:.1f} s after their registration")
if ready_at is None:
    print(f"driver: the 12 pairs did not answer within {READY:.0f} s; missing {missing}")
else:
    print(f"driver: the 12 pairs answered {ready_at - spawned_at:.1f} s after the spawn")
