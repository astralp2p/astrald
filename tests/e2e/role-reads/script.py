#!/usr/bin/env python3
"""Driver: what a trusted-member node, a manager node and plain members read on node1.

The driver acts and judges nothing. In the join-powers swarm, the User stores a
bait object in node1's local repository. Four askers then send the same probes
to node1 over the link (`target=node1`), each with its own node token:

- `jp-trusted`, a trusted member (asked `manage_user_data`);
- `jp-manager`, a manager (asked `manage_swarm`);
- `jp-leaf`, a Member that `jp-manager` admitted;
- `node2`, a Member that adopt-node adopted.

The driver records how each probe came back (allowed, refused or reset), and
what the swarm reads answered.

why every probe names node1 as its target: the asker's node relays the query
over its link, so node1 sees a network caller that is the asker's node, the
case `swarm-authz-matrix` probes for a stranger and node2.
why a whoami: it shows the probe reached node1 as the asker.
"""
import asyncio

import astral
from astral.errors import ProtocolError
from astral.object import Query

from lib.sessionio import load, write_facts
from lib.swarm import link

# why a deadline: a query that is never routed hangs rather than answering, and
# the client's default is 60 s.
DEADLINE = 15

BAIT = Query(query_string="role-reads bait")
# What a refusal names: the op's own, apphost's, or node1 rejecting the query
# before any op ran (the same marks swarm-authz-matrix reads).
REFUSAL_MARKS = ("not permitted", "origin not allowed", "query rejected", "denied")
ASKERS = ("jp-trusted", "jp-manager", "jp-leaf", "node2")


def probes(c, node1: str, bait: str) -> dict:
    """Each probe as a thunk, so its coroutine exists only when it runs."""
    t = {"target": node1}
    return {
        "apphost.whoami": lambda: c.apphost.whoami(**t),
        # the swarm's roster, which any member reads
        "user.info": lambda: c.user.info(**t),
        "user.swarm_status": lambda: c.user.swarm_status(**t),
        "user.list_siblings": lambda: c.user.list_siblings(**t),
        # the User's repository objects: trusted members and managers read them
        "objects.read": lambda: c.objects.read(bait, **t),
        "objects.contains": lambda: c.objects.contains("local", bait, **t),
        "objects.load": lambda: c.objects.load(bait, repo="local", **t),
        # no sibling lists the repositories; only the User and node1 do
        "objects.repositories": lambda: c.objects.repositories(**t),
        # network administration, a manager's alone
        "nodes.links": lambda: c.nodes.links(experimental=True, **t),
    }


def shown(v) -> str:
    """A short, comparable form of what an allowed probe answered."""
    if isinstance(v, list):
        return f"{len(v)} item(s)"
    return str(v)[:120]


async def attempt(thunk) -> dict:
    """Run one probe and record its outcome class and how it read."""
    try:
        v = await asyncio.wait_for(thunk(), DEADLINE)
    except Exception as e:  # noqa: BLE001 — every failure is recorded, not raised
        detail = f"{type(e).__name__}: {e}"[:300]
        if any(m in detail.lower() for m in REFUSAL_MARKS):
            return {"outcome": "refused", "detail": detail}
        if isinstance(e, (ConnectionResetError, ProtocolError)):
            return {"outcome": "reset", "detail": detail}
        return {"outcome": "error", "detail": detail}
    out = {"outcome": "allowed", "detail": "answered", "answer": shown(v)}
    if isinstance(v, list):
        out["identities"] = sorted(str(getattr(m, "identity", m)) for m in v)
    return out


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    n1 = nodes["node1"]

    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        (bait,) = await u.objects.store(BAIT, repo="local")
    bait = str(bait)

    # why: jp-leaf joined through jp-manager and was never told node1's address
    await link(n1, nodes["jp-leaf"])

    matrix = {}
    for name in ASKERS:
        asker = nodes[name]
        async with await astral.connect(asker["endpoint"], token=asker["token"]) as c:
            matrix[name] = {p: await attempt(t)
                            for p, t in probes(c, n1["identity"], bait).items()}

    write_facts({"role_reads": {"bait_id": bait, "matrix": matrix}})
    for name, row in matrix.items():
        allowed = sorted(p for p, r in row.items() if r["outcome"] == "allowed")
        other = sorted(f"{p}={r['outcome']}" for p, r in row.items()
                       if r["outcome"] not in ("allowed", "refused"))
        print(f"driver: {name}: allowed {allowed}; not refused cleanly {other}")


asyncio.run(main())
