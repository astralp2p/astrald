#!/usr/bin/env python3
"""Oracle: the request of the joiner is open on `key` and `carrier`, and nobody joined.

Each of `key` and `carrier` lists exactly one join request of `joiner`, open
and the same one, holds one signature of `joiner` on the proposal of its
membership and holds no membership of it. `joiner` reads itself `fresh`: it
has no manager and no ownership history (mod/sys `NodeState`).
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

# why a window: the carrier files the request, and the key node holds it after
# the next pull of the carrier's SwarmState.
CONVERGE = 60.0
POLL = 1.0
HOLDERS = ("key", "carrier")


async def view(node: dict, joiner: str, user: str) -> dict:
    """The join requests of joiner, its signatures and its memberships, as node reads its own set."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return {"requests": await joinreq.join_requests(c, joiner),
                "signatures": await joinreq.signatures(c, joiner),
                "memberships": await joinreq.memberships(c, joiner, user)}


def gaps(views: dict) -> list:
    """Every way the holders' views still differ from one open request that the
    joiner signed, and no membership."""
    out = []
    for name, v in views.items():
        if len(v["requests"]) != 1:
            out.append(f"{name} lists {len(v['requests'])} join requests of joiner")
        elif v["requests"][0][1] != joinreq.OPEN:
            out.append(f"{name} lists the request as {v['requests'][0][1]}")
        if len(v["signatures"]) != 1:
            out.append(f"{name} holds {len(v['signatures'])} signatures of joiner")
        if v["memberships"]:
            out.append(f"{name} holds a membership of joiner")
    ids = {v["requests"][0][0] for v in views.values() if len(v["requests"]) == 1}
    if len(ids) > 1:
        out.append("key and carrier list different requests")
    return out


async def settled(nodes: dict, f: dict) -> tuple:
    deadline = time.monotonic() + CONVERGE
    while True:
        views = {k: await view(nodes[k], f["joiner"], f["user"]) for k in HOLDERS}
        left = gaps(views)
        if not left or time.monotonic() >= deadline:
            return views, left
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]

    views, left = await settled(nodes, f)
    assert not left, "the join is not pending as the driver left it: " + "; ".join(left)
    async with await astral.connect(nodes["joiner"]["endpoint"], token=nodes["joiner"]["token"]) as c:
        state = (await c.user.info()).state
    assert state == "fresh", f"joiner reads itself {state!r}; want fresh"

    print("oracle: key and carrier list one open request of joiner, the same one, "
          f"its signature and no membership ({views['key']['requests'][0][0]}); joiner is fresh")


asyncio.run(main())
