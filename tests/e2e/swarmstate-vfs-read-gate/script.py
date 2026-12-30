#!/usr/bin/env python3
"""Driver: who reads node1's VFS `swarmstate` through the VFS ops.

The driver acts and judges nothing. node1's VFS `swarmstate` holds its
SwarmState as files, `/<kind>/<entry ID>`. The driver sends the same seven reads
to node1 as five askers and records how each came back:

- the User and node1 itself, whose reads the VFS allows without asking
  anyone (the controls);
- node2, a Member of the swarm, over the link;
- a linked stranger, a node claimed by another User, over its link to node1;
- an app that node1 hosts, which holds no SeeSwarm for the whole swarm.

The seven reads are: a listing of the root of that VFS, a listing of the kind
folder, a read and a stat of the file of node2's membership contract, a read and
a stat of a file that holds that same content under a name that is not its ID,
and a listing of the root of node1's VFS `default`, which holds no SwarmState.

why the misnamed file: the gate lets an entry path through only when the file's
content has the ID the path names (mod/user/src/swarm_state_read.go). No op adds
a file to the folder but the VFS's own write, which the node's token holds, so
the driver writes the content of a real entry under the name of an ID it does not
have, and takes the file away again when the askers are done.
why the stat beside each read: `vfs.read` answers raw bytes, so a refusal is a
rejected query with no reason, and a path that is not there rejects as well. A
stat of the path answers `not permitted` before it looks the path up.
why the User and node1 are in the matrix: they show the paths exist and the
misnamed file is there, so a refusal of a path is the gate's and not an absent
file's.
"""
import asyncio

import astral
from astral.objectid import object_id_of_bytes

from lib import swarmstate, vfsops
from lib.sessionio import load, write_facts

KIND = "mod.auth.signed_contract"
# the content of a real entry is written under a name that is not its ID
MISNAMED = object_id_of_bytes(b"swarmstate-vfs-read-gate: a name that is no file's ID")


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


async def membership_of(u, subject: str, issuer: str) -> str:
    """The ID of the SwarmState entry that is the contract `issuer` signed for
    `subject`, read as the User."""
    found = [id_ for id_, doc in (await swarmstate.entries(u)).items()
             if doc["Type"] == KIND
             and doc["Object"]["Contract"]["Subject"] == subject
             and doc["Object"]["Contract"]["Issuer"] == issuer]
    assert len(found) == 1, f"{len(found)} contracts of {subject} by {issuer}"
    return found[0]


async def probes(c, n1: str, entry: str, **kw) -> dict:
    """The seven reads of node1's VFSes by the caller `c` holds."""
    files = {"name": swarmstate.VFS, **kw}
    real, fake = f"/{KIND}/{entry}", f"/{KIND}/{MISNAMED}"
    return {
        "ls_swarmstate": await vfsops.ls(c, n1, "/", **files),
        "ls_kind": await vfsops.ls(c, n1, f"/{KIND}", **files),
        "read_entry": await vfsops.read(c, n1, real, **files),
        "stat_entry": await vfsops.stat(c, n1, real, **files),
        "read_misnamed": await vfsops.read(c, n1, fake, **files),
        "stat_misnamed": await vfsops.stat(c, n1, fake, **files),
        "ls_default": await vfsops.ls(c, n1, "/", **kw),
    }


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    n1, n2, s = nodes["node1"], nodes["node2"], nodes["gatestranger"]
    me = n1["identity"]

    await claim_and_link(n1, s)

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node:
        app = await node.apphost.register(name="gate-app")

        async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as user:
            entry = await membership_of(user, n2["identity"], me)
            real = await vfsops.read(user, me, f"/{KIND}/{entry}", name=swarmstate.VFS)
            assert real["outcome"] == "allowed" and real["id"] == entry, real
            content = await vfsops.fetch(user, me, f"/{KIND}/{entry}", name=swarmstate.VFS)

        planted = await vfsops.write(node, me, f"/{KIND}/{MISNAMED}", content, name=swarmstate.VFS)
        assert planted["outcome"] == "allowed", f"the misnamed file was not written: {planted}"
        assert planted["id"] == entry, planted

        matrix = {}
        try:
            async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as user:
                matrix["user"] = await probes(user, me, entry)
            matrix["node1"] = await probes(node, me, entry)
            async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
                matrix["member"] = await probes(c, me, entry, target=me)
            async with await astral.connect(s["endpoint"], token=s["token"]) as c:
                matrix["stranger"] = await probes(c, me, entry, target=me)
            async with await astral.connect(n1["endpoint"], token=app.token) as c:
                matrix["app"] = await probes(c, me, entry)
        finally:
            gone = await vfsops.remove(node, me, f"/{KIND}/{MISNAMED}", name=swarmstate.VFS)
        assert gone["outcome"] == "allowed", f"the misnamed file stays: {gone}"

    write_facts({"entry_id": entry, "kind": KIND, "misnamed_id": str(MISNAMED),
                 "matrix": matrix})
    for asker, row in matrix.items():
        print(f"driver: {asker}: " + ", ".join(f"{p}={r['outcome']}" for p, r in row.items()))


asyncio.run(main())
