#!/usr/bin/env python3
"""Oracle: an app reads the VFS it owns and no other, and the entries of
SwarmState that concern it with `user.read_swarm_state_entry` alone; the User and a manager node read every VFS and the owner
alone writes.

First the VFS of app1 before app1 used it: there was none. Then the matrix the
driver recorded: every call came back as the contract below says, and a call
that is not allowed is a plain refusal, never a missing path, a timeout or a
lost route. A refused write may read `reset` (see lib/vfsops.py); that one is
judged by state.

Then what the allowed calls answered: a read of an entry file hashes to the ID
its path names, the op answers an app the entry the User holds, a read of a file is the content its owner wrote, and each
listing names the owner's file.

Last the state, measured by the oracle as the User and never taken from the
driver: each owner's file holds what the owner wrote, the User's and node1's
writes landed, and none of the writes that were refused left a file anywhere:
not in the other app's VFS, not in node1's, not in app3's, not in app1's.
Three probes of its own repeat the calls that tell the roles apart: the Member
is refused app1's VFS, node1 reads app3's, and the User reads app2's.
"""
import asyncio

import astral
from astral.objectid import object_id_of_bytes

from lib import vfsops
from lib.sessionio import load

APPS = ("app1", "app2")
# SwarmState entries by the apps they concern (mod/apphost/src/authorizers.go,
# seesAppEntry): an app sees the app requests whose FiledBy or Subject is it,
# the answer to such a request that the User or a manager signed, and the
# contracts it is party to. The membership of node2 concerns no app.
CONCERNS = {
    "app1_contract": {"app1"}, "app1_request": {"app1"}, "app1_answer": {"app1"},
    "app2_contract": {"app2"}, "app2_request": {"app2"}, "app2_answer": {"app2"},
    "request_about_app2": {"app1", "app2"},
    "membership": set(),
}
ALLOW, DENY = "allowed", "denied"


def contract() -> dict:
    """call -> ALLOW or DENY, from the rules of mod/vfs/src/authorizers.go:
    the owner of a VFS reads and writes it (OwnerRole), the User and the node
    read and write any VFS, and the node's manager and every trusted member
    read any VFS and write none (mod/user/src/authorizers.go). An app is the
    owner of its own VFS alone, so it reads no file of node1's VFS
    `swarmstate`. It holds SeeSwarm for the entries that concern it, which is
    what `user.read_swarm_state_entry` asks."""
    want = {}
    for a in APPS:
        other = "app2" if a == "app1" else "app1"
        want[f"{a}.write.own"] = ALLOW
        want[f"{a}.ls.swarmstate"] = DENY
        for entry, apps in CONCERNS.items():
            for op in ("read", "stat"):
                want[f"{a}.{op}.{entry}"] = DENY
            want[f"{a}.entry.{entry}"] = ALLOW if a in apps else DENY
        for op in ("ls", "read", "stat"):
            want[f"{a}.{op}.own"] = ALLOW
            want[f"{a}.{op}.other"] = DENY
        want[f"{a}.write.other"] = DENY
        want[f"{a}.write.node1"] = DENY
        want[f"{a}.ls.node1"] = DENY
    want["app3.write.own"] = ALLOW
    for call in ("ls.app1", "read.app1", "read.app2", "ls.node1", "write.app1"):
        want[f"user.{call}"] = ALLOW
    for entry in CONCERNS:
        want[f"user.read.{entry}"] = ALLOW
    want["node1.read.app1"] = ALLOW
    want["node1.write.app1"] = ALLOW
    for op in ("ls", "read", "stat"):
        want[f"manager.{op}.app3"] = ALLOW
        want[f"member.{op}.app1"] = DENY
    want["manager.write.app3"] = DENY
    want["member.write.app1"] = DENY
    want["user2.ls.app3"] = ALLOW
    want["user2.read.app3"] = ALLOW
    return want


def check_matrix(matrix: dict, facts: dict) -> None:
    want = contract()
    assert set(matrix) == set(want), (
        f"calls the driver made, missing {sorted(set(want) - set(matrix))}, "
        f"unexpected {sorted(set(matrix) - set(want))}")
    for call, expected in want.items():
        r = matrix[call]
        op = call.split(".")[1]
        if expected == ALLOW:
            assert r["outcome"] == "allowed", f"{call}: refused within the contract: {r}"
            continue
        assert r["outcome"] != "allowed", f"{call}: granted beyond the contract: {r}"
        # a read rejects, with no reason; the other ops answer not permitted
        # (a write may lose that answer to a reset and is judged by state)
        ok = {"read": {"rejected"}, "write": {"refused", "reset"}}.get(op, {"refused"})
        assert r["outcome"] in ok, (
            f"{call}: {r['outcome']} ({r['detail']}), not a plain refusal {sorted(ok)} "
            "— the call never got a verdict")
        if r["outcome"] == "refused":
            assert r["detail"] == vfsops.NOT_PERMITTED, f"{call}: {r['detail']}"

    # a refused read is a refusal and not a missing path: its stat says why
    for a in APPS:
        for entry in CONCERNS:
            assert matrix[f"{a}.stat.{entry}"]["detail"] == vfsops.NOT_PERMITTED

    # what the allowed calls answered
    files = facts["files"]
    for call, r in matrix.items():
        asker, op, target = call.split(".")
        if r["outcome"] != "allowed":
            continue
        if target in CONCERNS:
            entry = facts["entries"][target]["id"]
            if op == "read":
                assert r["id"] == entry, f"{call}: the bytes hash to {r['id']}, not the entry {entry}"
            if op == "entry":
                assert r["doc"] == facts["entries"][target]["doc"], f"{call}: {r['doc']}"
        elif op == "write" and target == "own":
            assert r["id"] == str(object_id_of_bytes(files[asker]["data"].encode())), (
                f"{call}: the file holds other content than {asker} wrote")
        elif op == "read":
            app = asker if target == "own" else target
            assert app in files, f"{call}: reads the file of {app}"
            assert r["id"] == str(object_id_of_bytes(files[app]["data"].encode())), (
                f"{call}: the bytes are not what {app} wrote")
        elif op == "ls" and target in ("own", "app1", "app3"):
            app = asker if target == "own" else target
            assert files[app]["path"].rsplit("/", 1)[1] in r["names"], f"{call}: {r['names']}"


async def names(c, vfs: str, path: str, **kw) -> list:
    r = await vfsops.ls(c, vfs, path, **kw)
    assert r["outcome"] == "allowed", f"the oracle cannot list {path} of {vfs[:12]}…: {r}"
    return r["names"]


async def check_state(nodes: dict, facts: dict) -> None:
    n1, n2 = nodes["node1"], nodes["node2"]
    ids, files = facts["apps"], facts["files"]
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u, \
            await astral.connect(n2["endpoint"], token=n2["token"]) as node2:
        # each owner's file holds what its owner wrote
        for app, host_vfs in (("app1", ids["app1"]), ("app2", ids["app2"])):
            got = await vfsops.read(u, host_vfs, files[app]["path"])
            assert got["id"] == str(object_id_of_bytes(files[app]["data"].encode())), (
                f"{app}'s file is not what {app} wrote: {got}")
        # the writes that were allowed landed
        notes1 = await names(u, ids["app1"], "/notes")
        assert {"app1.txt", "by-user.txt", "by-node.txt"} <= set(notes1), notes1
        # no refused write left a file
        assert await names(u, ids["app2"], "/notes") == ["app2.txt"], (
            f"app2's VFS holds {await names(u, ids['app2'], '/notes')}")
        stray = {"app1-was-here", "app2-was-here", "node2-was-here", "node1-was-here"}
        assert not stray & set(notes1), f"app1's /notes holds {sorted(stray & set(notes1))}"
        assert not stray & set(await names(u, n1["identity"], "/")), (
            f"node1's VFS holds {sorted(stray & set(await names(u, n1['identity'], '/')))}")
        # why a token node2 mints: the User's token is node1's apphost token
        # and authenticates nowhere else.
        minted = str((await node2.apphost.create_token(facts["user_id"])).token)
        async with await astral.connect(n2["endpoint"], token=minted) as u2:
            notes3 = await names(u2, ids["app3"], "/notes")
            assert notes3 == ["app3.txt"], f"app3's VFS holds {notes3}"
            root3 = await names(u2, n2["identity"], "/")
            assert not stray & set(root3), f"node2's VFS holds {sorted(stray & set(root3))}"

    # the oracle's own probes: the roles that tell the calls apart
    me, other = n1["identity"], n2["identity"]
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        got = await vfsops.read(c, ids["app1"], files["app1"]["path"], target=me)
        assert got["outcome"] == "rejected", f"node1 served the Member app1's file: {got}"
        got = await vfsops.stat(c, ids["app1"], files["app1"]["path"], target=me)
        assert got["outcome"] == "refused", f"the Member's stat of app1's file: {got}"
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        got = await vfsops.read(c, ids["app3"], files["app3"]["path"], target=other)
        assert got["outcome"] == "allowed", f"node2 refused its manager app3's file: {got}"
        got = await vfsops.write(c, ids["app3"], "/node1-was-here", b"x", target=other)
        assert got["outcome"] in ("refused", "reset"), f"the manager wrote app3's VFS: {got}"
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as c:
        got = await vfsops.read(c, ids["app2"], files["app2"]["path"])
        assert got["outcome"] == "allowed", f"the User's read of app2's file: {got}"


async def main():
    doc = load()
    facts = doc["facts"]
    assert facts["before_first_use"] == {"outcome": "error", "detail": "no such vfs"}, (
        f"app1 had a VFS before its first use: {facts['before_first_use']}")
    check_matrix(facts["matrix"], facts)
    await check_state(doc["nodes"], facts)
    resets = sum(r["outcome"] == "reset" for r in facts["matrix"].values())
    print(f"oracle: {len(facts['matrix'])} calls read as the contract says; an app reads "
          "its own VFS and no other, and the entries of SwarmState that concern it "
          "with user.read_swarm_state_entry alone, the User and node1 read and write app1's VFS, the manager node "
          f"reads app3's and writes none, the Member neither; no refused write left "
          f"a file ({resets} resets judged by that state); the oracle's own probes agree")


asyncio.run(main())
