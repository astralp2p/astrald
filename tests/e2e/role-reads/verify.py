#!/usr/bin/env python3
"""Oracle: node1 answers each role what the authorizers grant it, and no more.

The contract, per asker (all over the link, each with its node's own token):

- every member reads the roster: `user.info`, `user.swarm_status` and
  `user.list_siblings` (`SeeSwarmAction`, which the member role answers);
- a trusted member also reads the User's repository objects: `objects.read`,
  `objects.contains` and `objects.load` (`ReadObjectAction` and
  `SearchObjectAction`, which the trusted-member role answers);
- a manager does too, since the manager role answers for the trusted-member
  role, and it alone reads the links of node1 (`SeeLinksAction`);
- a plain member (`jp-leaf`, `node2`) reads the roster and none of the
  objects;
- no sibling lists the repositories (`ListRepositoriesAction`: the User and the
  node itself).

Each asker's allowed set is exactly its contract and every other probe reads
as a refusal, never as a timeout or a lost route. An allowed object read
answers the bait, whose bytes hash to its ID, and every allowed roster read
answers the roster node1 holds itself, which the oracle reads as the User.
`apphost.whoami` shows each probe reached node1 as the asker.
"""
import asyncio

import astral
from astral.objectid import object_id_of_bytes

from lib.sessionio import load

SWARM_READS = {"user.info", "user.swarm_status", "user.list_siblings"}
OBJECT_READS = {"objects.read", "objects.contains", "objects.load"}
CONTROL = {"apphost.whoami"}
# why these two as well: `objects.repositories` shows no sibling lists the
# repositories, and `nodes.links` shows a manager reads more than a trusted member
PROBES = CONTROL | SWARM_READS | OBJECT_READS | {"objects.repositories", "nodes.links"}

ALLOWED = {
    "jp-trusted": CONTROL | SWARM_READS | OBJECT_READS,
    "jp-manager": CONTROL | SWARM_READS | OBJECT_READS | {"nodes.links"},
    "jp-leaf": CONTROL | SWARM_READS,
    "node2": CONTROL | SWARM_READS,
}

# What a refusal reads like: the op's own, or node1 rejecting the query before
# any op ran (objects.read answers raw bytes, so it refuses by rejecting).
REFUSAL = ("not permitted", "origin not allowed: network", "query rejected with code 1")
# What a refusal must not read like: each means the call never got a verdict.
NOT_A_REFUSAL = ("timeout", "timed out", "route_not_found", "routenotfound",
                 "nodeunavailable", "unknown target", "connection refused")


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]["role_reads"]
    bait, matrix = facts["bait_id"], facts["matrix"]

    assert set(matrix) == set(ALLOWED), f"askers probed: {sorted(matrix)}"
    for asker, row in matrix.items():
        assert set(row) == PROBES, f"{asker}: probes ran {sorted(row)}"
        allowed = {p for p, r in row.items() if r["outcome"] == "allowed"}
        assert allowed == ALLOWED[asker], (
            f"{asker}: node1 answered {sorted(allowed)}; the roles grant "
            f"{sorted(ALLOWED[asker])} — granted beyond it {sorted(allowed - ALLOWED[asker])}, "
            f"refused within it {sorted(ALLOWED[asker] - allowed)}")
        for probe, r in row.items():
            if r["outcome"] == "allowed":
                continue
            detail = r["detail"].lower()
            assert r["outcome"] == "refused", f"{asker} {probe}: {r['outcome']}: {r['detail']}"
            assert not any(m in detail for m in NOT_A_REFUSAL), (
                f"{asker} {probe}: failed without a verdict: {r['detail']}")
            assert any(m in detail for m in REFUSAL), (
                f"{asker} {probe}: {r['detail']} is not a refusal {REFUSAL}")
        # why: a whoami that names another node would make every refusal say
        # nothing about node1's view of this asker
        assert row["apphost.whoami"]["answer"] == nodes[asker]["identity"], (
            f"{asker}: node1 sees it as {row['apphost.whoami']['answer']}, "
            f"not {nodes[asker]['identity']}")

    n1 = nodes["node1"]
    async with await astral.connect(n1["endpoint"], token=doc["facts"]["user_token"]) as u:
        held = await u.objects.read(bait, repo="local")
        assert str(object_id_of_bytes(bytes(held))) == bait, (
            f"node1's copy of the bait {bait[:20]}… no longer hashes to it")
        roster = sorted(str(m.identity) for m in await u.user.swarm_status())
    for asker in ("jp-trusted", "jp-manager"):
        # why the content: an op that answers nothing is no read
        again = matrix[asker]["user.swarm_status"].get("identities")
        assert again == roster, (
            f"{asker}: swarm_status answered {again}, node1 holds {roster}")
    assert len(roster) >= 6, f"node1's roster is {roster}, want the six members"

    print("oracle: node1 answered the trusted member and the manager the repository "
          "objects and the roster, the manager its links as well, and the plain "
          "members the roster alone; nobody listed the repositories")


asyncio.run(main())
