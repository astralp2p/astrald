#!/usr/bin/env python3
"""Driver: four swarm nodes, 9 provider/consumer pairs, each first call routed
through the provider's node once sync delivered its hosted identity contract,
with no hosted identity contract pushed.

The flow runs in a Go program (driver/) built from this repository's pinned
astral-go: node3 and node4 join the swarm with manage_swarm, and each of the three
manager nodes' consumer calls each
remote provider once, on the provider's first available update, once the
consumer's node holds the provider's hosted identity contract. It prints one
JSON line of facts and judges nothing.
"""
import json
import os
import subprocess
import sys
from pathlib import Path

from lib.sessionio import write_facts

ROOT = Path(__file__).resolve().parents[3]

proc = subprocess.run(
    ["go", "run", "./tests/e2e/relay-contract-race/driver", "drive", os.environ["ASTRAL_TESTS_SESSION"]],
    cwd=ROOT, capture_output=True, text=True,
    env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false")},
)
sys.stderr.write(proc.stderr)
lines = [l for l in proc.stdout.splitlines() if l.startswith("{")]
facts = json.loads(lines[-1])["relay_contract_race"] if lines else {}
write_facts({"relay_contract_race": facts})
if proc.returncode != 0:
    sys.exit(f"driver: exit {proc.returncode}")
pairs = facts.get("pairs") or []
answered = sum(1 for p in pairs if p["answered"])
print(f"driver: {len(pairs)} first calls made, {answered} answered")
