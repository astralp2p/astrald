#!/usr/bin/env python3
"""Driver: who reads node1's SwarmState, through the VFS and through its own op.

The driver acts and judges nothing. node1's VFS `swarmstate` holds its
SwarmState as files, `/<kind>/<entry ID>`. The driver sends the same six reads to
node1 as five askers and records how each came back:

- the User and node1 itself, which may read every VFS of node1 (the controls);
- node2, a Member of the swarm that is no trusted member, over the link;
- a linked stranger, a node claimed by another User, over its link to node1;
- an app that node1 hosts, which holds no contract for a VFS of node1.

The six reads are: a listing of the root of that VFS, a listing of the kind
folder, a read and a stat of the file of node2's membership contract, a listing
of the root of node1's VFS `default`, and `user.read_swarm_state_entry` of that
same contract.

why the stat beside the read: `vfs.read` answers raw bytes, so a refusal is a
rejected query with no reason, and a path that is not there rejects as well. A
stat of the path answers `not permitted` before it looks the path up.
why the User and node1 are in the matrix: they show the paths exist, so a refusal
of a path is node1's rule and not an absent file.
"""
import asyncio

import astral
from astral.errors import AstralError, QueryRejected

from lib import swarmstate, vfsops
from lib.sessionio import load, write_facts

KIND = "mod.auth.signed_contract"
DEADLINE = 15


async def claim_and_link(n1: dict, s: dict) -> None:
    """A second User claims the stranger; the stranger links to node1 as itself.

    why a token-less bootstrap: it is how a second, unrelated User claims a
    node. why the stranger dials and node1 learns nothing: node1 should end
    this test holding no record of the stranger it did not have before.
    """
    async with await astral.connect(s["endpoint"]) as anon:
        await anon.user.bootstrap(None)
    async with await astral.connect(s["endpoint"], token=s["token"]) as c:
        await c.nodes.add_endpoint(n1["identity"], n1["lan_endpoint"], experimental=True)
        await c.nodes.new_link(n1["identity"], endpoint=n1["lan_endpoint"],
                               strategies="basic", experimental=True, timeout=60.0)


async def membership_of(u, subject: str, issuer: str) -> tuple[str, dict]:
    """The ID and the envelope of the SwarmState entry that is the contract
    `issuer` signed for `subject`, read as the User."""
    found = [(id_, doc) for id_, doc in (await swarmstate.entries(u)).items()
             if doc["Type"] == KIND
             and doc["Object"]["Contract"]["Subject"] == subject
             and doc["Object"]["Contract"]["Issuer"] == issuer]
    assert len(found) == 1, f"{len(found)} contracts of {subject} by {issuer}"
    return found[0]


async def op_read(c, entry: str, **kw) -> dict:
    """`user.read_swarm_state_entry` as an outcome: `doc` is the entry it
    answered."""
    try:
        doc = await asyncio.wait_for(swarmstate.entry(c, entry, **kw), DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        rejected = isinstance(e, QueryRejected) and e.code == 1
        return {"outcome": "rejected" if rejected else "error",
                "detail": f"{type(e).__name__}: {e}"[:300]}
    if doc["Type"] == "error_message":
        text = str(doc["Object"])
        return {"outcome": "refused" if text == vfsops.NOT_PERMITTED else "error",
                "detail": text}
    return {"outcome": "allowed", "doc": doc}


async def probes(c, n1: str, entry: str, **kw) -> dict:
    """The six reads of node1's SwarmState by the caller `c` holds."""
    files = {"name": swarmstate.VFS, **kw}
    path = f"/{KIND}/{entry}"
    return {
        "ls_swarmstate": await vfsops.ls(c, n1, "/", **files),
        "ls_kind": await vfsops.ls(c, n1, f"/{KIND}", **files),
        "read_entry": await vfsops.read(c, n1, path, **files),
        "stat_entry": await vfsops.stat(c, n1, path, **files),
        "ls_default": await vfsops.ls(c, n1, "/", **kw),
        "op_entry": await op_read(c, entry, **kw),
    }


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    n1, n2, s = nodes["node1"], nodes["node2"], nodes["gatestranger"]
    me = n1["identity"]

    await claim_and_link(n1, s)

    matrix = {}
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as user:
        entry, signed = await membership_of(user, n2["identity"], me)
        matrix["user"] = await probes(user, me, entry)
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node:
        app = await node.apphost.register(name="gate-app")
        matrix["node1"] = await probes(node, me, entry)
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        matrix["member"] = await probes(c, me, entry, target=me)
    async with await astral.connect(s["endpoint"], token=s["token"]) as c:
        matrix["stranger"] = await probes(c, me, entry, target=me)
    async with await astral.connect(n1["endpoint"], token=app.token) as c:
        matrix["app"] = await probes(c, me, entry)

    write_facts({"entry_id": entry, "kind": KIND, "entry_doc": signed, "matrix": matrix})
    for asker, row in matrix.items():
        print(f"driver: {asker}: " + ", ".join(f"{p}={r['outcome']}" for p, r in row.items()))


asyncio.run(main())
