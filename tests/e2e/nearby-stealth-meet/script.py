#!/usr/bin/env python3
"""Driver: the reflector joins node1's swarm, then waits for it, node1 and node2 to find each other.

The driver acts and judges nothing. It records each node's swarm, then the
still unowned reflector calls user.join through node1 while the User answers
on node1 (lib.swarm.admit), with no endpoint given. While each node's log is
recorded, the driver waits, with no scan, no endpoint and no alias, until
node1 and the reflector list each other linked and node2 and the reflector
list each other (the meet), and then until the reflector lists node1 as
verified from a status other than the one it held at the join (the
recognition). It records the views at the meet and the time of each.

why the log: node1 and node2 hold the reflector, unowned, as a verified
visible node under its IP. The join sets the reflector's active contract,
which sends its stealth status at once (mod/user/src/contracts.go
onActiveContractChanged); its user changes, and nearby emits PeerSeen for a
node whose user changed (mod/nearby/src/cache.go storeVerified). Each user
module logs what it does with the PeerSeen (mod/user/src/peer_seen.go).

why the recognition comes later: node1's last status reached the reflector
while it was unowned, so the reflector cached it unrecognised (astral-docs
protocols/nearby/README.md, status processing step 4). The reflector verifies
node1 only at node1's next periodic status, at most 95 s after the join.

why a status other than the one held at the join: nearby-adopt claims node1
seconds before this test, so the reflector may still hold node1's Visible,
adoptable status from before that claim. That entry is verified and lives
5 min (statusTTL), and it drops node1's later Stealth status while the
reflector is unowned (astral-docs protocols/nearby/README.md, status
processing step 7). Only node1's next status after the reflector's join
shows what node1 broadcasts as the User's node.
"""
import asyncio
import time

import astral
from astral.errors import AstralError

from lib import jsonops, nearby
from lib.nodelog import LogTap
from lib.sessionio import load, write_facts
from lib.swarm import admit

# why: node1 and node2 meet the joined reflector within seconds; the reflector
# recognises node1 only at node1's next periodic status, at most 95 s after
# the join, plus guest stalls
CONVERGE = 240.0
POLL = 2.0
# the user module's nearby lines (mod/user/src/peer_seen.go)
NEEDLES = ("nearby peer", "is nearby at")


async def members(node: dict, token: str | None = None) -> dict | None:
    """identity -> linked, as node's swarm lists it; None without a swarm."""
    try:
        async with await astral.connect(node["endpoint"], token=token or node["token"]) as c:
            return {str(m.identity): bool(m.linked) for m in await c.user.swarm_status()
                    if m.identity is not None}
    except AstralError:
        return None


async def listing(node: dict) -> list:
    """node's nearby entries; none when the call fails."""
    try:
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            return await nearby.statuses(c)
    except (AstralError, jsonops.OpError):
        return []


def met(v: dict, ids: dict) -> bool:
    n1, n2, r = ids["node1"], ids["node2"], ids["reflector"]
    return (v["node1"] is not None and v["node1"].get(r) is True
            and v["reflector"] is not None and v["reflector"].get(n1) is True
            and v["node2"] is not None and r in v["node2"]
            and n2 in v["reflector"])


def fresh(entry: dict | None, held: dict | None) -> bool:
    """Whether entry is a verified status other than held."""
    return entry is not None and (held is None or entry["nonce"] != held["nonce"])


async def converge(nodes: dict, ids: dict, held: dict | None) -> dict:
    """The swarm views at the meet, the meet's time and the reflector's recognition of node1.

    Polls every POLL s until the pair met and the reflector lists node1 as
    verified from a status other than `held`, its entry of node1 at the join,
    or CONVERGE s pass. Times are in s from the first poll; a meet
    that never came carries the last views and the time the wait ended.
    """
    t0 = time.monotonic()
    clock = lambda: round(time.monotonic() - t0, 1)  # noqa: E731
    out = {"after": None, "converged": None, "met": False, "recognised": None}
    while True:
        if not out["met"]:
            views = {k: await members(nodes[k]) for k in ids}
            if met(views, ids):
                out.update(after=views, converged=clock(), met=True)
        if out["met"] and fresh(nearby.of(await listing(nodes["reflector"]), ids["node1"]), held):
            out["recognised"] = clock()
            return out
        if clock() >= CONVERGE:
            break
        await asyncio.sleep(POLL)
    if not out["met"]:
        out.update(after=views, converged=clock())
    return out


async def main():
    doc = load()
    nodes, user = doc["nodes"], doc["facts"]["nearby_user"]
    ids = {k: nodes[k]["identity"] for k in ("node1", "node2", "reflector")}
    n1, n2, r = nodes["node1"], nodes["node2"], nodes["reflector"]

    before = {"node1": await members(n1), "node2": await members(n2)}

    async with LogTap(n1) as t1, LogTap(n2) as t2, LogTap(r) as tr:
        held = nearby.of(await listing(r), ids["node1"])
        signed = await admit(n1, r, user["token"])
        joined = {"issuer": signed["Contract"]["Issuer"], "subject": signed["Contract"]["Subject"]}

        seen = await converge(nodes, ids, held)
        entries = {
            "node1_of_reflector": nearby.of(await listing(n1), ids["reflector"]),
            "node2_of_reflector": nearby.of(await listing(n2), ids["reflector"]),
            "reflector_of_node1": nearby.of(await listing(r), ids["node1"]),
        }
        modes = {}
        for k in ids:
            async with await astral.connect(nodes[k]["endpoint"], token=nodes[k]["token"]) as c:
                modes[k] = await nearby.stored_mode(c)
        taps = {"node1": t1, "node2": t2, "reflector": tr}

    write_facts({"nearby_stealth": {
        "user": user["identity"], "joined": joined,
        "before": before, **seen, "entries": entries, "modes": modes,
        "reflector_held_node1": held,
        "log": {k: t.find(*NEEDLES) for k, t in taps.items()},
        "taps": {k: t.state() for k, t in taps.items()},
    }})
    print(f"driver: reflector joined for {joined['issuer'][:16]}…; "
          f"met={seen['met']} after {seen['converged']:.0f}s; "
          f"reflector recognised node1 at {seen['recognised']}s")


asyncio.run(main())
