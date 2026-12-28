#!/usr/bin/env python3
"""Oracle: every step held, and a fresh app finds both nodes on its own."""
import os
import subprocess
import sys
from pathlib import Path

from lib.sessionio import load

ROOT = Path(__file__).resolve().parents[3]
STEPS = ["both_nodes_offered", "hidden_leaves", "shown_returns"]

facts = load()["facts"].get("sys_device_facts", {})
missing = [s for s in STEPS if not facts.get(s)]
assert not missing, f"steps that did not hold: {missing}"

proc = subprocess.run(
    ["go", "run", "./tests/e2e/sys-device-facts/driver", "verify", os.environ["ASTRAL_TESTS_SESSION"]],
    cwd=ROOT, capture_output=True, text=True,
    env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false")},
)
sys.stderr.write(proc.stderr)
assert proc.returncode == 0, f"oracle discovery failed: exit {proc.returncode}"
print(proc.stdout.strip())
