#!/usr/bin/env python3
"""Driver: an app signs for a key the node does not hold.

signer1 joins the swarm of a User that signer-key made with user.bootstrap, so
the User's key is signer-key's and signer1 holds none. astral-py has no curve
math without coincurve, so the rest of the flow runs in a Go program (driver/)
built from this repository's astral-go: an app binds the User's key on signer1,
and the User signs through it. The program takes the User's key from
SIGNER_APP_USER_KEY and prints one JSON line of facts: which steps held.

why signer-key: `user.bootstrap(key=...)` claims a node with a key only an app
holds, but the app binds the key before the claim, and nothing grants
mod.auth.register_signer_action on an unclaimed node. The membership of a
joining node is signed on the node that holds the key, and the node that joins
holds none.
"""
import asyncio
import json
import os
import subprocess
import sys
from pathlib import Path

import astral

from lib import claim, swarm
from lib.sessionio import load, write_facts

ROOT = Path(__file__).resolve().parents[3]
# why: the path user.bootstrap derives the User's key along (astrald
# `mod/user/module.go`, UserKeyPath).
PATH = "m/1791'/0'/0'/0/0"


async def user_key() -> str:
    """Make a User on signer-key, join signer1 to its swarm; the User's key as hex."""
    nodes = load()["nodes"]
    key, joiner = nodes["signer-key"], nodes["signer1"]
    async with await astral.connect(key["endpoint"], token=key["token"]) as c:
        made = await claim.bootstrap(c)
        seed = await c.bip137sig.seed(made["Mnemonic"])
        secret = await c.bip137sig.derive_key(seed, path=PATH)
    await swarm.link(key, joiner)
    await swarm.admit(key, joiner, made["Token"])
    return bytes(secret.key).hex()


def main():
    secret = asyncio.run(user_key())
    proc = subprocess.run(
        ["go", "run", "./tests/e2e/signer-app/driver", os.environ["ASTRAL_TESTS_SESSION"]],
        cwd=ROOT, capture_output=True, text=True,
        env={**os.environ, "GOFLAGS": os.environ.get("GOFLAGS", "-buildvcs=false"),
             "SIGNER_APP_USER_KEY": secret},
    )
    sys.stderr.write(proc.stderr)
    lines = [l for l in proc.stdout.splitlines() if l.startswith("{")]
    if lines:
        write_facts(json.loads(lines[-1]))
    if proc.returncode != 0:
        sys.exit(f"driver: exit {proc.returncode}")
    print("driver: the signer app ran")


main()
