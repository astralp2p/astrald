#!/usr/bin/env python3
"""Oracle: both authorizers survived the restart, and each removal is its own.

The runner restarts node1 between driver and oracle (test.toml `restart`).
Every check is the oracle's own read on node1's token:

- node1 was restarted exactly once since the driver ran;
- `auth.list_authorizers` lists the action-wide and the actor-specific
  assignment of the action, each with the driver's endpoint, and no other;
- removing the actor-specific one leaves the action-wide one, and removing
  that leaves none.
"""
import asyncio

import astral

from lib.sessionio import load

WIDE = "*"


async def assignments(c, action: str) -> dict:
    """actor, or `*` for the action-wide one, -> endpoint, for one action."""
    return {WIDE if a.actor is None or a.actor.is_zero else str(a.actor): a.endpoint
            for a in await c.auth.list_authorizers() if a.action == action}


async def main():
    doc = load()
    f = doc["facts"]["authorizers"]
    action, endpoint, actor = f["action"], f["endpoint"], f["actor"]
    n1 = doc["nodes"]["node1"]
    restarted = (n1.get("restarts") or 0) - f["restarts_before"]
    assert restarted == 1, f"node1 restarted {restarted} time(s) since the driver, want 1"

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        # why: a failed check would leave an action-wide assignment to an
        # authority nobody runs, which every later test on the node meets.
        try:
            got = await assignments(c, action)
            assert got == {WIDE: endpoint, actor: endpoint}, (
                f"after the restart node1 lists {got}, want both assignments of {action}")

            await c.auth.remove_authorizer(action, actor=actor)
            got = await assignments(c, action)
            assert got == {WIDE: endpoint}, (
                f"after removing the actor-specific one node1 lists {got}, want the action-wide one")

            await c.auth.remove_authorizer(action)
            got = await assignments(c, action)
            assert not got, f"after removing the action-wide one node1 still lists {got}"
        except BaseException:
            await c.auth.remove_authorizer(action, actor=actor)
            await c.auth.remove_authorizer(action)
            raise

    print("oracle: both authorizers survived the restart and were removed one by one")


asyncio.run(main())
