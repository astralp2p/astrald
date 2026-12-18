#!/usr/bin/env python3
"""Driver: the F3 chain's join step; node5 joins the swarm with its own app.

node1 and node5 learn each other's endpoint (no other member learns node5's),
node5 joins through node1 while the User answers there, the driver registers
node5's app and waits until node5 holds the hosted identity contract of every
member's `f3` app and every member holds node5's app's, and the `f3` mesh app
is spawned on node5 as the registered app. The driver waits up to 60 s from
the join until all 20 pairs of the five apps answer since the join.

why the wait for the contracts: discovery shows a provider before the
consumer's node holds the provider's hosted identity contract, and a call made
then fails with route_not_found. The request for a discovery clause that the
app made used to delay its follow past that sync; it is gone, so the wait is
explicit (as swarm-churn-setup and swarm-apps-talk).

It judges nothing and records the `churn_join` fact: {adopted_at (the join's
time; swarm-survives-churn reads the key), synced_at, ready_at (null when the
20 pairs did not answer within 60 s), missing, unsynced, app (node5's app
id)}.
"""
import asyncio
import time

from lib import meshapps
from lib.sessionio import load, write_facts
from lib.swarm import admit, link

NAMES = ["node1", "node2", "node3", "node4", "node5"]
PREFIX = "f3"
RECOVER = 60.0


async def join(doc: dict) -> float:
    """node1 and node5 meet, and node5 joins through node1 while the User
    answers there; the time of the membership."""
    n1, n5 = doc["nodes"]["node1"], doc["nodes"]["node5"]
    await link(n1, n5)
    await admit(n1, n5, doc["facts"]["user_token"])
    return time.time()


async def prepare(doc: dict):
    """node5's app, registered, once every pair of the five nodes holds the
    other's app's hosted identity contract or 30 s passed; (astral-py
    AccessToken, the pairs (c, p) whose node c named no host p for p's app)."""
    nodes = doc["nodes"]
    token = (await meshapps.register(nodes, ["node5"]))["node5"]
    app = {**doc["facts"]["churn_setup"]["apps"], "node5": str(token.identity)}
    return token, await meshapps.wait_synced(nodes, NAMES, app)


doc = load()
meshapps.binary()
adopted_at = asyncio.run(join(doc))
token, unsynced = asyncio.run(prepare(doc))
synced_at = time.time()
meshapps.spawn(PREFIX, doc["nodes"], ["node5"], service=PREFIX, period=1.0, keep_removed=True,
               user_token=doc["facts"]["user_token"], app_tokens={"node5": token.token})
state = meshapps.wait_ready(PREFIX, ["node5"], timeout=RECOVER)["node5"]
left = max(0.0, adopted_at + RECOVER - time.time())
ready_at, missing = meshapps.wait_answering(PREFIX, NAMES, since=adopted_at, timeout=left)
write_facts({"churn_join": {"adopted_at": adopted_at, "synced_at": synced_at,
                            "ready_at": ready_at,
                            "missing": [f"{c}->{p}" for c, p in missing],
                            "unsynced": [f"{c}->{p}" for c, p in unsynced],
                            "app": state["app"]}})
print(f"driver: the contracts synced {synced_at - adopted_at:.1f} s after node5's join; "
      f"unsynced {unsynced}")
if ready_at is None:
    print(f"driver: the 20 pairs did not answer within {RECOVER:.0f} s of node5's join; "
          f"missing {missing}")
else:
    print(f"driver: the 20 pairs answered {ready_at - adopted_at:.1f} s after node5's join")
