#!/usr/bin/env python3
"""Oracle: 9 provider/consumer pairs on four swarm nodes, each answered on the
first call through the provider's node, with no hosted identity contract pushed.

Every step held; each consumer's node held each remote provider's hosted
identity contract within 30 s of the provider's first update, by sync alone;
each consumer (on node1, node3 and node4, the manager nodes) called each
remote provider once, and every call was answered,
with no error (so no route_not_found), in under 1.5 s; each provider served each
remote consumer exactly once (no retry). The oracle repeats the story with fresh
identities (`driver verify`).
"""
import os
import subprocess
import sys
from collections import Counter
from pathlib import Path

from lib.sessionio import load

ROOT = Path(__file__).resolve().parents[3]
NAMES = ["node1", "node2", "node3", "node4"]
CONSUMERS = ["node1", "node3", "node4"]
STEPS = ["node3_and_node4_joined", "four_nodes_linked_pairwise",
         "follows_open_and_complete", "providers_advertised"]
BUDGET_MS = 1500

facts = load()["facts"].get("relay_contract_race", {})
steps = facts.get("steps", {})
missing = [s for s in STEPS if not steps.get(s)]
assert not missing, f"steps that did not hold: {missing}"

pairs = facts["pairs"]
want = {(c, p) for c in CONSUMERS for p in NAMES if c != p}
got = Counter((p["consumer"], p["provider"]) for p in pairs)
assert set(got) == want and all(n == 1 for n in got.values()), \
    f"pairs called {dict(got)}; want each of the 9 ordered pairs once"
failed = [p for p in pairs if not p["answered"] or p.get("err")]
assert not failed, f"calls not answered: {failed}"
slow = [p for p in pairs if p["ms"] >= BUDGET_MS]
assert not slow, f"first calls at or over {BUDGET_MS} ms: {slow}"

for name in NAMES:
    want_callers = sorted(facts["consumers"][c] for c in CONSUMERS if c != name)
    served = sorted(facts["served"].get(name) or [])
    assert served == want_callers, \
        f"the provider on {name} served {served}; want each remote consumer once: {want_callers}"

proc = subprocess.run(
    ["go", "run", "./tests/e2e/relay-contract-race/driver", "verify", os.environ["ASTRAL_TESTS_SESSION"]],
    cwd=ROOT, capture_output=True, text=True,
    env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false")},
)
sys.stderr.write(proc.stderr)
assert proc.returncode == 0, f"oracle story failed: exit {proc.returncode}"
ms = sorted(p["ms"] for p in pairs)
print(f"oracle: 9/9 pairs answered on the first call through the provider's "
      f"node, {ms[0]}-{ms[-1]} ms; the story held again with fresh identities")
