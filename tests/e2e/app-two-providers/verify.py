#!/usr/bin/env python3
"""Oracle: every step held, and the story holds again on its own.

The oracle repeats the whole story with fresh identities (`driver verify`):
a consumer on node1 that asked its host for discovery of echo-pair finds a
provider of echo-pair on node1 and one on node2 with reach=swarm, and each
provider answers the one call made to it, and no other; an app without a
permit following the private service sees neither private provider, the User,
discovering it on the same node, sees both, and the app's open follow shows
both once the app asks its host for the permit.
"""
import os
import subprocess
import sys
from pathlib import Path

from lib.sessionio import load

ROOT = Path(__file__).resolve().parents[3]
STEPS = ["consumer_found_both", "node1_knows_both_hosts", "each_provider_echoed",
         "each_provider_answered_its_own_call",
         "follow_starts_without_private_providers", "user_sees_both_private_providers",
         "grant_shows_both_without_reopen"]

facts = load()["facts"].get("app_two_providers", {})
missing = [s for s in STEPS if not facts.get(s)]
assert not missing, f"steps that did not hold: {missing}"

proc = subprocess.run(
    ["go", "run", "./tests/e2e/app-two-providers/driver", "verify", os.environ["ASTRAL_TESTS_SESSION"]],
    cwd=ROOT, capture_output=True, text=True,
    env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false")},
)
sys.stderr.write(proc.stderr)
assert proc.returncode == 0, f"oracle story failed: exit {proc.returncode}"
print("oracle: an app on node1 finds providers on node1 and node2, and each answers its own call")
