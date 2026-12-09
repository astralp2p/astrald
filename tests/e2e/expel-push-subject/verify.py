#!/usr/bin/env python3
"""Oracle: a ban the User issues on node1 lives in SwarmState: node2 pulls it,
and node3, its subject, learns it and leaves the swarm.

- node1's SwarmState holds exactly one expulsion of node3, issued by the User
  (`mod/user/src/expel.go` Expel adds it);
- node2's SwarmState holds that same entry within CONVERGE seconds, read with
  node2's own token through `user.follow_swarm_state`. node1 pushes the ban to
  node3 alone, and node2's receiver keeps a pushed ban out of its SwarmState,
  so the entry reached node2 by the SwarmState sync;
- node3 reads itself `unclaimed` within LEAVE seconds, and its log holds the
  leave (`mod/user/src/expel.go`, leaveSwarm).
"""
import asyncio
import time

import astral

from lib import nodefs
from lib.sessionio import load
from lib.swarmstate import expulsions

CONVERGE = 30.0    # node2 pulls an entry of a linked member as it is added
LEAVE = 30.0       # node1's push brings node3 its ban over a new link
POLL = 0.5
LEFT = "leaving the swarm: this node is expelled"


async def bans_of(node: dict, token: str, subject: str) -> dict:
    """The expulsions of subject in node's SwarmState: entry ID -> issuer."""
    async with await astral.connect(node["endpoint"], token=token) as c:
        return {i: e["Issuer"] for i, e in (await expulsions(c)).items()
                if e["Subject"] == subject}


async def until_held(node: dict, subject: str, entry: str) -> dict:
    """node's expulsions of subject once they hold entry, or at the deadline."""
    deadline = time.monotonic() + CONVERGE
    held = await bans_of(node, node["token"], subject)
    while entry not in held and time.monotonic() < deadline:
        await asyncio.sleep(POLL)
        held = await bans_of(node, node["token"], subject)
    return held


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
    assert facts["push_subject"]["expelled_id"] == id3, (
        f"the driver expelled {facts['push_subject']['expelled_id']}, "
        f"not node3 {id3}")

    on1 = await bans_of(n1, facts["user_token"], id3)
    assert list(on1.values()) == [user_id], (
        f"node1's SwarmState holds the expulsions {on1} of node3; want one, "
        f"issued by the User {user_id}")
    (entry,) = on1

    on2 = await until_held(n2, id3, entry)
    assert on2.get(entry) == user_id, (
        f"node2's SwarmState does not hold node1's ban {entry} of node3 "
        f"within {CONVERGE:.0f} s: {on2}")

    state = await until_left(n3)
    assert state == "unclaimed", (
        f"node3 reads itself {state!r} {LEAVE:.0f} s after the oracle's "
        "start; want unclaimed: it never learned its ban")
    assert LEFT in nodefs.log(n3), (
        f"node3's log holds no {LEFT!r}: leaveSwarm never ran")
    print(f"oracle: node1 and node2 hold the ban {entry[:16]}… of node3 in "
          "SwarmState; node3 learned it and left the swarm")


asyncio.run(main())
