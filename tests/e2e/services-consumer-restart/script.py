#!/usr/bin/env python3
"""Driver: a consumer app on node1 follows a service with a reconnecting Watcher.

Both apps are long-lived processes (lib/apps.py) that outlive this driver: the
harness restarts node1 after it (test.toml `restart`), and while_down.py and
the oracle find the same processes again. Provider A on node2 advertises the
service; the consumer on node1 follows it with reach=swarm through the SDK's
Watcher started with WithReconnect, and records the Watcher's offerings,
Stale, Synced and the number of follow ends in its state file. The driver
waits until the Watcher holds provider A after a boundary, not stale, and
records what while_down.py and the oracle compare against. It also registers
provider B on node2, which while_down.py serves with B's token.
"""
import asyncio
import json
import os
import subprocess

from lib import apps, swarm
from lib.sessionio import load, write_facts

PKG = "tests/e2e/services-consumer-restart/driver"
BIN = "services-consumer-restart-driver"
PROVIDER_A = "services-consumer-restart-provider-a"
CONSUMER = "services-consumer-restart-consumer"

doc = load()
node1, node2 = doc["nodes"]["node1"], doc["nodes"]["node2"]


def env(node):
    return {"APP_NODE_ENDPOINT": node["endpoint"], "APP_NODE_TOKEN": node["token"]}


def register(binary, node):
    """An app that binary registers on node: its identity and token."""
    p = subprocess.run([binary, "register"], env={**os.environ, **env(node)},
                       capture_output=True, text=True, timeout=60)
    assert p.returncode == 0, f"driver register: exit {p.returncode}\n{p.stderr}"
    return json.loads(p.stdout)


binary = apps.build_go(PKG, BIN)
# why B now: only B's advertise binding starts while node1 is down, while
# while_down.py runs; node2 approves its own registrations, as the harness
# turns register_self_approve on
app_a, app_b = register(binary, node2), register(binary, node2)
provider = apps.spawn(PROVIDER_A, [binary, "provide"], env={
    "APP_NODE_ENDPOINT": node2["endpoint"], "APP_TOKEN": app_a["token"]})
a = provider.wait_state(lambda s: s.get("advertised"), timeout=60)

# why the driver registers the consumer and waits: node2 answers the follow
# node1 carries in the consumer's name only once node2 holds the consumer's
# hosted identity contract, which the swarm state sync alone delivers
app_c = register(binary, node1)
asyncio.run(swarm.await_host(node2, app_c["identity"], node1["identity"]))
consumer = apps.spawn(CONSUMER, [binary, "watch"],
                      env={**env(node1), "APP_TOKEN": app_c["token"]})
held = consumer.wait_state(
    lambda s: s.get("initial") and s.get("synced", 0) >= 1 and not s.get("stale")
    and a["identity"] in s.get("offerings", []), timeout=60)

write_facts({"services_consumer_restart": {
    "provider_a": a["identity"],
    "provider_a_pid": provider.pid,
    "provider_b": app_b["identity"],
    "provider_b_token": app_b["token"],
    "consumer": held["identity"],
    "consumer_pid": consumer.pid,
    "node1_endpoint": node1["endpoint"],
    "node1_restarts_before": node1.get("restarts") or 0,
    "node2_restarts_before": node2.get("restarts") or 0,
    "synced_before": held["synced"],
    "ends_before": held["ends"],
}})
print(f"driver: the Watcher on node1 holds provider {a['identity'][:12]}… on node2 "
      f"after {held['synced']} boundary(ies), not stale ({held['initial']}); both "
      "apps keep running through node1's restart")
