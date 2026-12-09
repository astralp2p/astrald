#!/usr/bin/env python3
"""Oracle: a node expelled while it was down learns its ban when it comes
back, and leaves the swarm.

The runner stopped node3, `while_down.py` had the User expel node3 on node1
and waited until node2's SwarmState held the ban, and node3 started again,
still holding its contract. Claims:

- node3 was restarted exactly once;
- node1's SwarmState holds exactly one expulsion of node3, issued by the
  User, and node2's SwarmState holds the same entry, read with node2's own
  token through `user.follow_swarm_state`;
- node3 reads itself `unclaimed` within LEAVE seconds of the oracle's start
  (the ban reaches it by the expulsion sync at its first link with a holder),
  and its log holds the leave (`mod/user/src/expel.go`, leaveSwarm).
"""
import asyncio
import time

import astral

from lib import nodefs
from lib.sessionio import load
from lib.swarmstate import expulsions

LEAVE = 60.0       # node3 reaches a holder of its ban at its first link
POLL = 0.5
LEFT = "leaving the swarm: this node is expelled"


async def bans_of(node: dict, token: str, subject: str) -> dict:
    """The expulsions of subject in node's SwarmState: entry ID -> issuer."""
    async with await astral.connect(node["endpoint"], token=token) as c:
        return {i: e["Issuer"] for i, e in (await expulsions(c)).items()
                if e["Subject"] == subject}


async def node_state(c) -> str:
    """node3's state as node3 reads it, `leaving` while it cannot say.

    why: between storing the ban and clearing its contract, node3 is still
    claimed but no longer a member, so user.info answers its own token "not
    permitted" (expel-propagation, Also observed).
    """
    try:
        return (await c.user.info()).state
    except astral.errors.RemoteError as e:
        if e.message != "not permitted":
            raise
        return "leaving"


async def until_left(node: dict) -> str:
    """node3's state once it left the swarm, or at the deadline."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        deadline = time.monotonic() + LEAVE
        state = await node_state(c)
        while state in ("claimed", "leaving") and time.monotonic() < deadline:
            await asyncio.sleep(POLL)
            state = await node_state(c)
    return state


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    facts = doc["facts"]
    user_id, id3 = facts["user_id"], n3["identity"]

    before = facts["push_subject_offline"]["node3_restarts_before"]
    restarts = (n3.get("restarts") or 0) - before
    assert restarts == 1, f"node3 was restarted {restarts} times, not once"

    on1 = await bans_of(n1, facts["user_token"], id3)
    assert list(on1.values()) == [user_id], (
        f"node1's SwarmState holds the expulsions {on1} of node3; want one, "
        f"issued by the User {user_id}")
    on2 = await bans_of(n2, n2["token"], id3)
    assert on2 == on1, (
        f"node2's SwarmState holds the expulsions {on2} of node3; want "
        f"node1's {on1}")

    state = await until_left(n3)
    assert state == "unclaimed", (
        f"node3 reads itself {state!r} {LEAVE:.0f} s after it came back; "
        "want unclaimed: it never learned its ban")
    assert LEFT in nodefs.log(n3), (
        f"node3's log holds no {LEFT!r}: leaveSwarm never ran")
    print("oracle: node1 and node2 hold node1's ban of node3 in SwarmState; "
          "node3 learned it after its restart and left the swarm")


asyncio.run(main())
