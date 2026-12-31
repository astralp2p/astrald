#!/usr/bin/env python3
"""Oracle: the VFS ops serve node1's SwarmState files to the User and node1 alone
among the five askers, and a Member reads the entry with
`user.read_swarm_state_entry`.

Two judgements. First the matrix the driver recorded: each asker's allowed set is
exactly the contract below, every read that is not allowed is a refusal and no
other failure, and what the allowed reads answered is the entry itself.

Then node1 as the oracle reads it: the entry is still there and hashes to its ID,
the Member is refused its file and reads it with the op, and the stranger, who is
claimed by another User and no member of this swarm, is refused both.
"""
import asyncio

import astral

from lib import swarmstate, vfsops
from lib.sessionio import load

DEADLINE = 15

PROBES = ("ls_swarmstate", "ls_kind", "read_entry", "stat_entry", "ls_default", "op_entry")
# The contract under test: mod.vfs.read_action for the five VFS reads and
# mod.user.see_swarm_action for the op.
# why the member gets the op alone: it holds SeeSwarm, and no rule of
# mod.vfs.read_action passes a member that is no trusted member.
# why the app and the stranger get none: an app sees only the entries that concern
# it and the entry read here is node2's membership, and a node that is no member
# sees none.
ALLOWED = {
    "user": set(PROBES),
    "node1": set(PROBES),
    "member": {"op_entry"},
    "stranger": set(),
    "app": set(),
}
# what a refusal reads like: `vfs.read` answers raw bytes and so rejects, and
# the other ops answer an error_message
REFUSAL = {"read_entry": "rejected"}


def check_matrix(matrix: dict, entry: str, kind: str, signed: dict) -> None:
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
        if (r := row["read_entry"])["outcome"] == "allowed":
            assert r["id"] == entry, (
                f"{asker}: the file's bytes hash to {r['id']}, not the entry {entry}")
        if (r := row["stat_entry"])["outcome"] == "allowed":
            assert r["id"] == entry and not r["folder"], f"{asker} stat_entry: {r}"
        if (r := row["ls_swarmstate"])["outcome"] == "allowed":
            assert kind in r["names"], f"{asker}: the root lists {r['names']}, not {kind}"
        if (r := row["ls_kind"])["outcome"] == "allowed":
            assert entry in r["names"], f"{asker}: {kind} lists {r['names']}, not the entry"
        if (r := row["op_entry"])["outcome"] == "allowed":
            assert r["doc"] == signed, f"{asker}: the op answered {r['doc']}, not {signed}"


async def own_probes(nodes: dict, facts: dict) -> None:
    n1, n2, s = nodes["node1"], nodes["node2"], nodes["gatestranger"]
    me, entry = n1["identity"], facts["entry_id"]
    path = f"/{facts['kind']}/{entry}"

    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        got = await vfsops.read(u, me, path, name=swarmstate.VFS)
        assert got["outcome"] == "allowed" and got["id"] == entry, (
            f"node1's copy of the entry no longer hashes to {entry}: {got}")
        roster = {str(m.identity) for m in await u.user.swarm_status()}
        assert s["identity"] not in roster, "the stranger is in node1's roster"

    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        got = await vfsops.read(c, me, path, name=swarmstate.VFS, target=me)
        assert got["outcome"] == "rejected", f"the Member's vfs.read of the entry: {got}"
        doc = await asyncio.wait_for(swarmstate.entry(c, entry, target=me), DEADLINE)
        assert doc == facts["entry_doc"], f"the Member's read of the entry: {doc}"

    async with await astral.connect(s["endpoint"], token=s["token"]) as c:
        who = await asyncio.wait_for(c.apphost.whoami(target=me), DEADLINE)
        assert str(who) == s["identity"], f"node1 sees the stranger as {who}"
        got = await vfsops.read(c, me, path, name=swarmstate.VFS, target=me)
        assert got["outcome"] == "rejected", f"node1 served the file to the stranger: {got}"
        doc = await asyncio.wait_for(swarmstate.entry(c, entry, target=me), DEADLINE)
        assert doc == {"Type": "error_message", "Object": vfsops.NOT_PERMITTED}, (
            f"node1 answered the stranger's read of the entry: {doc}")
        info = await c.user.info()
    owner = str(info.contract.contract.issuer) if info.contract else None
    # why: the stranger's own User must be another User, or it probed as a
    # member of this swarm.
    assert info.state == "claimed" and owner and owner != facts["user_id"], (
        f"the stranger is {info.state}, owned by {owner}")


async def main():
    doc = load()
    facts = {**doc["facts"]}
    check_matrix(facts["matrix"], facts["entry_id"], facts["kind"], facts["entry_doc"])
    await own_probes(doc["nodes"], facts)
    print(f"oracle: node1 served its SwarmState files to the User and itself alone; "
          f"the Member read the entry {facts['entry_id'][:20]}… with "
          "user.read_swarm_state_entry, and the stranger and the hosted app read "
          "nothing; the oracle's own probes agree")


asyncio.run(main())
