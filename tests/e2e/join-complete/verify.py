#!/usr/bin/env python3
"""Oracle: the joiner is a member after one request and one membership.

`joiner` reads itself `claimed` under the User and lists `key`, `carrier` and
itself as members, and `key` and `carrier` list it; `key` reads itself claimed
under the User, and `carrier` under `key`. Each of the three nodes
holds exactly the one request recorded, fulfilled, one membership of `joiner`
signed by the User that names it, and one signature of `joiner` on its
proposal: the restarts and the repeated calls filed nothing more.

why key issues carrier's contract: key holds the manager role from
user.bootstrap and carrier joined through it for no power (join-pending-setup),
so the carrier node of that join, key, proposed and signed the membership
itself (proposeJoin, mod/user/src/join_filing.go). carrier holds no manager role, so the User issues joiner's.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

# why a window: joiner pulls the SwarmState of carrier once it is claimed, and
# the other nodes list it as a member after their next pull.
CONVERGE = 60.0
POLL = 1.0
NODES = ("key", "carrier", "joiner")


async def view(node: dict, joiner: str, user: str) -> dict:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        info = await c.user.info()
        return {"state": info.state, "user": str(info.user_id) if info.user_id else None,
                "members": sorted(str(m.identity) for m in await c.user.swarm_status()
                                  if m.identity is not None),
                "requests": await joinreq.join_requests(c, joiner),
                "signatures": await joinreq.signatures(c, joiner),
                "memberships": await joinreq.memberships(c, joiner, user)}


def gaps(views: dict, f: dict, request: str) -> list:
    """Every way the views still differ from one request, one membership, the swarm of three."""
    roster = sorted(f[k] for k in NODES)
    out = []
    for name, v in views.items():
        # note: user is the issuer of the active contract (astral-py user_id).
        if v["state"] != "claimed" or v["user"] != (f["key"] if name == "carrier" else f["user"]):
            out.append(f"{name} reads itself {v['state']!r} under {v['user']}")
        if v["members"] != roster:
            out.append(f"{name} lists {len(v['members'])} members, not the three")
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
        views = {k: await view(nodes[k], f["joiner"], f["user"]) for k in NODES}
        left = gaps(views, f, request)
        if not left or time.monotonic() >= deadline:
            return left
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    request = doc["facts"]["join_joiner_restart"]["request"]

    left = await settled(nodes, f, request)
    assert not left, "the swarm is not whole after the join: " + "; ".join(left)

    print(f"oracle: joiner is claimed; key, carrier and joiner list the three members, "
          f"the one request {request} fulfilled, one membership of joiner and one signature")


asyncio.run(main())
