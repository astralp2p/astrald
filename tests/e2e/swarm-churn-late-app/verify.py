#!/usr/bin/env python3
"""Oracle: an app that registered while a sibling was down is reached by that
sibling's app once the sibling returns and holds the app's contract.

- node2 restarted once, the other nodes not;
- the event time is the oracle's start, once node2 runs again; within 30 s
  node2 names node1 as the late app's host: a member not linked when an app
  registers receives its contract through its swarm state follow of a member
  that holds it (astral-docs topics/app-routing.md, Reach); resolution asks no
  member for a contract it lacks;
- within 60 s of the event every pair of the six apps answers since then (D11);
- node2's app's first call to the late app that started after node2 named its
  host answered `ok`;
- every app still runs.

why the first call after the contract, not the first call: node2's app follows
as the User on node1 (lib/meshapps.py spawn), so its follow reports the late
app while node2 is down, and its calls until node2 returns fail at node2's
endpoint. A call node2 routes before it holds the late app's contract fails
with route_not_found, a window the operator accepted when the pull of a missing
contract was deleted; the oracle judges the call after it.
"""
import asyncio
import time

from lib import apps, meshapps, swarm
from lib.sessionio import load

NAMES = ["node1", "node2", "node3", "node4", "node5", "late"]
NODES = ["node1", "node2", "node3", "node4", "node5"]
PREFIX = "f3"
RECOVER = 60.0
POLL = 0.5

event = time.time()
doc = load()
f = doc["facts"]["churn_late_app"]
want = {n: f["restarts"][n] + (1 if n == "node2" else 0) for n in NODES}
got = {n: doc["nodes"][n]["restarts"] for n in NODES}
assert got == want, f"restart counts {got}; want {want} (node2 once, the others not)"

states = meshapps.states(PREFIX, NAMES)
late = states["late"].get("app")
assert late, "the late app wrote no state: while_down.py never registered it"

n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
try:
    asyncio.run(swarm.await_host(n2, late, n1["identity"]))
except TimeoutError as e:
    raise AssertionError(f"node2 never received the late app's hosted identity contract "
                         f"after its return: {e}") from None
synced = time.time()

at, missing = meshapps.wait_answering(PREFIX, NAMES, since=event, timeout=RECOVER)
assert at is not None, (f"pairs not answering within {RECOVER:.0f} s of node2's return: "
                        f"{missing}")
took = at - event


def first_since(t: float) -> dict | None:
    """node2's app's first finished call to the late app that started at or
    after t."""
    return next((c for c in meshapps.calls(PREFIX, "node2")
                 if c["to"] == late and c["kind"] == "app" and c["t0"] >= t), None)


deadline = event + RECOVER
while (first := first_since(synced)) is None and time.time() < deadline:
    time.sleep(POLL)
assert first is not None, (
    f"node2's app finished no call to the late app within {RECOVER:.0f} s of node2's "
    "return after node2 named its host")
assert first["outcome"] == "ok", (
    f"node2's app's first call to the late app after node2 named its host ended "
    f"{first['outcome']}; want ok")
dead = [n for n in NAMES if not apps.get(meshapps.app_name(PREFIX, n)).alive()]
assert not dead, f"the f3 apps of {dead} no longer run"

print(f"oracle: node2 held the late app's contract {synced - event:.1f} s after its return; "
      f"recovery {took:.1f} s for the 30 pairs; node2's app's first call to the late app "
      f"{late[:12]}… after that answered ok in {first['ms']:.0f} ms")
