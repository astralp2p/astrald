#!/usr/bin/env python3
"""Oracle: an entry node1 added while node3 was down reaches node3 through
SwarmState alone.

The runner stopped node3, `while_down.py` had node1 file a request to expel a
throwaway identity, and node3 started again. node1 pushes no request, and the
sweep that used to deliver entries is gone, so only SwarmState sync can bring
node3 the entry. Claims:

- node3 was restarted exactly once;
- node1, node2 and node3 each hold, within CONVERGE seconds of the oracle's
  start, one expel request filed by node1 for the throwaway identity, read
  with the node's own token through `user.follow_swarm_state` and
  `user.read_swarm_state_entry` (`lib/swarmstate.py`);
- the three hold the same entry.
"""
import asyncio
import time

import astral

from lib import jsonops
from lib.sessionio import load
from lib.swarmstate import filed_expel_requests

CONVERGE = 60.0    # node3 links a holder after its start, then pulls the entry
POLL = 1.0


async def until_held(node: dict, filer: str, subject: str,
                     deadline: float) -> tuple:
    """The expel requests of filer for subject in node's SwarmState, once
    there are any or at the deadline, and the last refusal of a read. It reads
    at least once.

    why the refusals: SeeSwarm refuses a node until it has loaded its active
    contract (AuthorizeSeeSwarm), and user.follow_swarm_state does not wait
    for it, so node3's first reads after its start may be refused.
    """
    held, refused = {}, None
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        while True:
            try:
                held = await filed_expel_requests(c, filer, subject)
            except jsonops.OpError as e:
                refused = e
            if held or time.monotonic() >= deadline:
                break
            await asyncio.sleep(POLL)
    return held, refused


async def main():
    doc = load()
    nodes = {n: doc["nodes"][n] for n in ("node1", "node2", "node3")}
    facts = doc["facts"]["swarm_state_sync"]
    filer, subject = nodes["node1"]["identity"], facts["subject"]

    restarts = (nodes["node3"].get("restarts") or 0) - facts["node3_restarts_before"]
    assert restarts == 1, f"node3 was restarted {restarts} times, not once"

    # why one deadline: CONVERGE counts from the oracle's start, not from each
    # node's turn
    deadline = time.monotonic() + CONVERGE
    held = {}
    for name, node in nodes.items():
        held[name], refused = await until_held(node, filer, subject, deadline)
        assert len(held[name]) == 1, (
            f"{name}'s SwarmState holds {sorted(held[name])} as node1's expel "
            f"requests for {subject} {CONVERGE:.0f} s after the oracle's "
            f"start; want exactly one (last refusal: {refused})")
    assert held["node1"] == held["node2"] == held["node3"], (
        f"the nodes hold different entries of node1's request: {held}")

    (entry,) = held["node1"]
    print(f"oracle: node3 holds node1's request {entry[:16]}… to expel "
          f"{subject[:16]}…, filed while it was down, and so do node1 and node2")


asyncio.run(main())
