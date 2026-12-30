#!/usr/bin/env python3
"""Oracle: a Member reads node1's VFS `swarmstate` through the VFS ops, a linked
stranger and a hosted app do not, and an entry path whose file holds another ID
is refused to all three.

Three judgements. First the matrix the driver recorded: each asker's allowed set
is exactly the contract below, every read that is not allowed is a refusal and
no other failure, and what the allowed reads answered is the entry itself, the
file's content hashing to the ID its path names.

Then the fixture, so the refusals say something: the User and node1 read the
misnamed file, its content has the ID of the real entry and not the ID of its
name, and the Member's listing of the kind folder names it. A refusal of a file
that was never there would read the same.

Last, node1 as the oracle reads it, and probes of its own: the driver took the
misnamed file away, the real entry is still there and still hashes to its ID,
the Member reads it again and the stranger, who is claimed by another User and
no member of this swarm, is refused again.
"""
import asyncio

import astral
from astral.errors import AstralError

from lib import swarmstate, vfsops
from lib.sessionio import load

DEADLINE = 15

PROBES = ("ls_swarmstate", "ls_kind", "read_entry", "stat_entry",
          "read_misnamed", "stat_misnamed", "ls_default")
# The contract under test (mod/user/src/swarm_state_read.go): SeeSwarm for the
# whole swarm answers a listing of the root and of a kind folder, and SeeSwarm
# for the entry answers a path whose file holds the ID it names. The User and
# node1 read any file of node1's VFSes and need no question.
# why the member gets four: a member holds SeeSwarm, the misnamed file fails the
# ID match, and node1's VFS `default` holds no SwarmState.
# why the app and the stranger get none: neither holds SeeSwarm for the whole
# swarm, the app sees only the entries that concern it and the entry read here
# is node2's membership, and a node that is no member sees none.
ALLOWED = {
    "user": set(PROBES),
    "node1": set(PROBES),
    "member": {"ls_swarmstate", "ls_kind", "read_entry", "stat_entry"},
    "stranger": set(),
    "app": set(),
}
# what a refusal reads like: `vfs.read` answers raw bytes and so rejects, and
# the other ops answer an error_message
REFUSAL = {"read_entry": "rejected", "read_misnamed": "rejected"}


def check_matrix(matrix: dict, entry: str, kind: str, misnamed: str) -> None:
    assert set(matrix) == set(ALLOWED), f"askers probed: {sorted(matrix)}"
    for asker, row in matrix.items():
        assert set(row) == set(PROBES), f"{asker}: probes ran {sorted(row)}"
        allowed = {p for p, r in row.items() if r["outcome"] == "allowed"}
        assert allowed == ALLOWED[asker], (
            f"{asker}: node1 answered {sorted(allowed)}; the contract grants "
            f"{sorted(ALLOWED[asker])} — granted beyond it "
            f"{sorted(allowed - ALLOWED[asker])}, refused within it "
            f"{sorted(ALLOWED[asker] - allowed)}")
        for probe, r in row.items():
            if r["outcome"] == "allowed":
                continue
            want = REFUSAL.get(probe, "refused")
            assert r["outcome"] == want, (
                f"{asker} {probe}: {r['outcome']} ({r['detail']}), not a plain "
                f"refusal ({want}) — it never got a verdict")
            if want == "refused":
                assert r["detail"] == vfsops.NOT_PERMITTED, f"{asker} {probe}: {r['detail']}"

    # what the allowed reads answered
    for asker, row in matrix.items():
        for probe in ("read_entry", "read_misnamed"):
            r = row[probe]
            if r["outcome"] == "allowed":
                assert r["id"] == entry, (
                    f"{asker} {probe}: the bytes hash to {r['id']}, not the entry {entry}")
        for probe in ("stat_entry", "stat_misnamed"):
            r = row[probe]
            if r["outcome"] == "allowed":
                assert r["id"] == entry and not r["folder"], f"{asker} {probe}: {r}"
        if row["ls_swarmstate"]["outcome"] == "allowed":
            assert kind in row["ls_swarmstate"]["names"], (
                f"{asker}: the root lists {row['ls_swarmstate']['names']}, not {kind}")
        if row["ls_kind"]["outcome"] == "allowed":
            names = row["ls_kind"]["names"]
            assert entry in names and misnamed in names, (
                f"{asker}: {kind} lists {names}, without the entry or the misnamed file")

    # the fixture: the file the gate refuses is there, and holds the other ID
    assert misnamed != entry, "the misnamed file is named by its own ID"
    for asker in ("user", "node1"):
        row = matrix[asker]
        assert row["read_misnamed"]["id"] == entry != misnamed, (
            f"{asker} read the misnamed file as {row['read_misnamed']}")


async def own_probes(nodes: dict, facts: dict) -> None:
    n1, n2, s = nodes["node1"], nodes["node2"], nodes["gatestranger"]
    me, entry, kind = n1["identity"], facts["entry_id"], facts["kind"]
    path = f"/{kind}/{entry}"

    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        got = await vfsops.read(u, me, path, name=swarmstate.VFS)
        assert got["outcome"] == "allowed" and got["id"] == entry, (
            f"node1's copy of the entry no longer hashes to {entry}: {got}")
        listed = await vfsops.ls(u, me, f"/{kind}", name=swarmstate.VFS)
        assert listed["outcome"] == "allowed", listed
        assert facts["misnamed_id"] not in listed["names"], (
            f"the misnamed file is still in {kind}")
        roster = {str(m.identity) for m in await u.user.swarm_status()}
        assert s["identity"] not in roster, "the stranger is in node1's roster"

    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        got = await vfsops.read(c, me, path, name=swarmstate.VFS, target=me)
        assert got["outcome"] == "allowed" and got["id"] == entry, (
            f"the Member's read of the entry: {got}")

    async with await astral.connect(s["endpoint"], token=s["token"]) as c:
        who = await asyncio.wait_for(c.apphost.whoami(target=me), DEADLINE)
        assert str(who) == s["identity"], f"node1 sees the stranger as {who}"
        got = await vfsops.read(c, me, path, name=swarmstate.VFS, target=me)
        assert got["outcome"] != "allowed", f"node1 served the entry to the stranger: {got}"
        listed = await vfsops.ls(c, me, "/", name=swarmstate.VFS, target=me)
        assert listed["outcome"] in ("refused", "rejected"), (
            f"the stranger's listing of the swarm state: {listed}")
        info = await c.user.info()
    owner = str(info.contract.contract.issuer) if info.contract else None
    # why: the stranger's own User must be another User, or it probed as a
    # member of this swarm.
    assert info.state == "claimed" and owner and owner != facts["user_id"], (
        f"the stranger is {info.state}, owned by {owner}")


async def main():
    doc = load()
    facts = {**doc["facts"]}
    check_matrix(facts["matrix"], facts["entry_id"], facts["kind"], facts["misnamed_id"])
    await own_probes(doc["nodes"], facts)
    m = facts["matrix"]
    print(f"oracle: node1 answered the Member {sorted(ALLOWED['member'])} and the "
          f"stranger and the hosted app nothing; the misnamed file "
          f"{facts['misnamed_id'][:20]}… holds the entry {facts['entry_id'][:20]}… "
          f"and the User read it while the Member was refused "
          f"({m['member']['read_misnamed']['outcome']}); node1's state and the "
          "oracle's own probes agree")


asyncio.run(main())
