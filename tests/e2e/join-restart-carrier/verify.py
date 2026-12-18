#!/usr/bin/env python3
"""Oracle: the request of the joiner outlives a restart of the carrier.

The runner restarts `carrier` between driver and oracle (test.toml `restart`).
Claims, each read from the node's own token:

- `carrier` was restarted exactly once since the driver ran, and reads itself
  `claimed` under the same issuer, `key`;
- `carrier` and `key` each list exactly the one join request of `joiner` the
  driver recorded, still open, and `carrier` still holds the joiner's one
  signature on the proposal of its membership;
- `key` and `carrier` list each other as linked, within a window.

why key issues carrier's contract: key holds the manager role from
user.bootstrap and carrier joined through it for no power (join-pending-setup),
so the carrier node of that join, key, proposed and signed the membership
itself (proposeJoin, mod/user/src/join_filing.go).
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

# why a window: carrier's links died with its process; it links key again
# through its maintain-link task, and key follows its SwarmState again.
CONVERGE = 60.0
POLL = 1.0
HOLDERS = ("key", "carrier")


async def view(node: dict, peer: str, joiner: str) -> dict:
    """What node reads of the request of joiner and of its link to peer."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return {"requests": await joinreq.join_requests(c, joiner),
                "signatures": await joinreq.signatures(c, joiner),
                "peer_linked": any(str(m.identity) == peer and m.linked
                                   for m in await c.user.swarm_status())}


def gaps(views: dict, request: str) -> list:
    """Every way the views still differ from the recorded open request, linked."""
    out = []
    for name, v in views.items():
        if v["requests"] != [(request, joinreq.OPEN)]:
            out.append(f"{name} lists {v['requests']}, not the open request {request}")
        if not v["peer_linked"]:
            out.append(f"{name} does not list its peer as linked")
    if len(views["carrier"]["signatures"]) != 1:
        out.append(f"carrier holds {len(views['carrier']['signatures'])} signatures of joiner")
    return out


async def settled(nodes: dict, f: dict, request: str) -> list:
    peers = {"key": nodes["carrier"]["identity"], "carrier": nodes["key"]["identity"]}
    deadline = time.monotonic() + CONVERGE
    while True:
        views = {k: await view(nodes[k], peers[k], f["joiner"]) for k in HOLDERS}
        left = gaps(views, request)
        if not left or time.monotonic() >= deadline:
            return left
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    r = doc["facts"]["join_carrier_restart"]

    restarts = (nodes["carrier"].get("restarts") or 0) - r["restarts_before"]
    assert restarts == 1, f"carrier was restarted {restarts} times between driver and oracle, not once"
    async with await astral.connect(nodes["carrier"]["endpoint"], token=nodes["carrier"]["token"]) as c:
        info = await c.user.info()
    # note: user_id is the issuer of the active contract (astral-py).
    assert info.state == "claimed" and str(info.user_id) == f["key"], (
        f"carrier reads itself {info.state!r} under {info.user_id!s} after the restart; "
        f"want claimed under key {f['key']}")

    left = await settled(nodes, f, r["request"])
    assert not left, "the request did not survive the restart of carrier: " + "; ".join(left)

    print(f"oracle: carrier restarted once; key and carrier list the open request "
          f"{r['request']} of joiner, and carrier holds the joiner's signature")


asyncio.run(main())
