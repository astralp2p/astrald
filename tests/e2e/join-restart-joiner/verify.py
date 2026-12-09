#!/usr/bin/env python3
"""Oracle: the User's answer completed the membership while the joiner was down.

The runner stopped `joiner`, ran `while_down.py` and started it again (test.toml
`restart`). Claims, each read from the node's own token:

- `joiner` was restarted exactly once since the driver ran, and still reads
  itself `unclaimed`: nothing handed it the membership yet;
- `key` and `carrier` each list exactly the one request recorded, fulfilled,
  hold one membership of `joiner` that the User signed and that names the
  request, and one signature of `joiner` on its proposal.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

# why a window: the membership reaches the nodes that did not assemble it by
# a pull of the assembler's SwarmState.
CONVERGE = 60.0
POLL = 1.0
HOLDERS = ("key", "carrier")


async def view(node: dict, joiner: str, user: str) -> dict:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return {"requests": await joinreq.join_requests(c, joiner),
                "signatures": await joinreq.signatures(c, joiner),
                "memberships": await joinreq.memberships(c, joiner, user)}


def gaps(views: dict, request: str) -> list:
    """Every way the views still differ from one fulfilled request, one membership."""
    out = []
    for name, v in views.items():
        if v["requests"] != [(request, joinreq.FULFILLED)]:
            out.append(f"{name} lists {v['requests']}, not {request} fulfilled")
        if len(v["signatures"]) != 1:
            out.append(f"{name} holds {len(v['signatures'])} signatures of joiner")
        if len(v["memberships"]) != 1:
            out.append(f"{name} holds {len(v['memberships'])} memberships of joiner")
        elif v["memberships"][0]["Contract"]["RequestID"] != request:
            out.append(f"{name}'s membership of joiner names another request")
    return out


async def settled(nodes: dict, f: dict, request: str) -> list:
    deadline = time.monotonic() + CONVERGE
    while True:
        views = {k: await view(nodes[k], f["joiner"], f["user"]) for k in HOLDERS}
        left = gaps(views, request)
        if not left or time.monotonic() >= deadline:
            return left
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    r = doc["facts"]["join_joiner_restart"]

    restarts = (nodes["joiner"].get("restarts") or 0) - r["restarts_before"]
    assert restarts == 1, f"joiner was restarted {restarts} times between driver and oracle, not once"
    async with await astral.connect(nodes["joiner"]["endpoint"], token=nodes["joiner"]["token"]) as c:
        state = (await c.user.info()).state
    assert state == "unclaimed", f"joiner reads itself {state!r} after the restart; want unclaimed"

    left = await settled(nodes, f, r["request"])
    assert not left, "the answer did not complete the membership: " + "; ".join(left)

    print(f"oracle: joiner restarted once and is unclaimed; key and carrier list "
          f"{r['request']} fulfilled with one membership of joiner and one signature")


asyncio.run(main())
