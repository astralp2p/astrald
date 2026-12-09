"""A scenario whose flow runs in a Go program.

The program lives in the scenario's `driver/` and is built from this
repository's pinned astral-go, as `tests/e2e/services-swarm` does. A script
runs it with `drive` or `verify`; both read the session view the runner wrote
(`ASTRAL_TESTS_SESSION`). The program prints its facts as one JSON line, and
`drive` returns that object, which the script hands to `write_facts`.

why Go: astral-py has no client for the SwarmState ops and no codec for their
entries, so a flow that reads or plants an entry runs in astral-go.
"""
import json
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def run(scenario: str, mode: str) -> str:
    """The stdout of `driver <mode>` of the scenario. A failing program exits
    this script with its own text on stderr."""
    proc = subprocess.run(
        ["go", "run", f"./tests/e2e/{scenario}/driver", mode,
         os.environ["ASTRAL_TESTS_SESSION"]],
        cwd=ROOT, capture_output=True, text=True,
        env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false")},
    )
    sys.stderr.write(proc.stderr)
    if proc.returncode != 0:
        sys.exit(f"{mode}: the Go driver of {scenario} exited {proc.returncode}")
    return proc.stdout


def drive(scenario: str) -> dict:
    """Run `driver drive` and return the JSON object of its last line."""
    lines = [l for l in run(scenario, "drive").splitlines() if l.startswith("{")]
    if not lines:
        sys.exit(f"drive: the Go driver of {scenario} printed no facts")
    return json.loads(lines[-1])


def verify(scenario: str) -> None:
    """Run `driver verify` and print what it says."""
    print(run(scenario, "verify").strip())
