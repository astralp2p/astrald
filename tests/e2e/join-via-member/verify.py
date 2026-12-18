#!/usr/bin/env python3
"""Oracle: a member without the User key carries a join and cannot complete it,
and leaves nothing behind; the node that holds the key answers it, and the
swarm agrees.

Two kinds of judgement. The driver's record first:

- the join through node2 did not end while nobody answered, and the User's
  answer on node2 was refused at the signing of the membership with the text
  the node gives when the issuer's key is not among its own (the User's key is
  node1's, and only a key holder can sign it);
- while the request waited, the latecomer was still `fresh`, neither node1's
  nor node2's roster held the latecomer, only the two nodes there before, and
  node2 listed exactly one request of it, open;
- the User's answer on node1 completed the join, and the membership names the
  User as issuer and the latecomer as subject.

Then what the nodes hold now, each asked on its own token: the latecomer is
claimed by the same User, node2 by node1, and within a window `user.swarm_status` lists
exactly node1, node2 and the latecomer on every node, with `user.list_siblings`
and the linked members exactly the other two. Exact sets, so a roster that
omits the latecomer on a sibling, or lists a stranger, fails.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

# The text of a signing that finds no key for the issuer (mod/crypto/errors.go
# ErrKeyNotHeld); the rest names the key and the ways to hold one.
NOT_HELD = "no signing scheme available for key"
# why a window: the sync that follows a join is asynchronous; node2 was never
# told where the latecomer is.
CONVERGE = 30.0
POLL = 1.0


def names(ids, by_id) -> str:
    return "[" + ", ".join(by_id.get(i, i[:12] + "…") for i in ids) + "]"


async def observe(c) -> dict:
    members = await c.user.swarm_status()
    sibs = await c.user.list_siblings()
    return {
        "members": sorted(str(m.identity) for m in members
                          if m.identity is not None),
        "linked": sorted(str(m.identity) for m in members
                         if m.linked and m.identity is not None),
        "siblings": sorted(str(s) for s in sibs),
    }


def check_record(f: dict, ids: dict, by_id: dict, user_id: str) -> None:
    r2 = f["join_via_node2"]
    assert not r2["ended"], (
        "the join through node2 ended although nobody had answered: a member "
        "without the User key completed it")
    assert NOT_HELD in r2["answer_on_node2"], (
        f"the User's answer on node2 was {r2['answer_on_node2']!r}, not a "
        f"refusal that reads {NOT_HELD!r}: the refusal is not the missing "
        "issuer key's")

    waiting = f["waiting"]
    assert waiting["latecomer_state"] == "fresh", (
        f"the latecomer is {waiting['latecomer_state']!r} while its request "
        "waits, not fresh (a partial membership)")
    before = sorted([ids["node1"], ids["node2"]])
    for name, roster in waiting["rosters"].items():
        assert roster == before, (
            f"{name} lists {names(roster, by_id)} while the request waits, "
            f"not exactly {names(before, by_id)} (debris of the refused answer)")
    assert [status for _, status in waiting["requests"]] == [joinreq.OPEN], (
        f"node2 lists {waiting['requests']} of the latecomer, not one open request")

    a = f["answered"]
    assert a["issuer"] == user_id and a["subject"] == ids["jvm-latecomer"], (
        f"the membership node1's answer completed names issuer {a['issuer']} "
        f"and subject {a['subject']}, not the User {user_id} and the latecomer")


async def main():
    doc = load()
    nodes = {n: doc["nodes"][n] for n in ("node1", "node2", "jvm-latecomer")}
    ids = {n: nodes[n]["identity"] for n in nodes}
    by_id = {v: k for k, v in ids.items()}
    roster = sorted(ids.values())
    user_id = doc["facts"]["user_id"]

    check_record(doc["facts"], ids, by_id, user_id)

    for name, node in nodes.items():
        others = sorted(set(roster) - {ids[name]})
        async with await astral.connect(node["endpoint"],
                                        token=node["token"]) as c:
            info = await c.user.info()
            # why node1 for node2: node1 holds the manager role from
            # user.bootstrap and node2 joined through it for no power
            # (adopt-node), so node1 issued node2's membership (proposeJoin,
            # mod/user/src/join_filing.go). node2 holds no manager role, so the
            # latecomer's is the User's.
            # note: user_id is the issuer of the active contract (astral-py).
            want = ids["node1"] if name == "node2" else user_id
            assert info.state == "claimed" and str(info.user_id) == want, (
                f"{name} is {info.state!r} under {info.user_id!s}, not "
                f"claimed under {want}")

            deadline = time.monotonic() + CONVERGE
            got = await observe(c)
            while ((got["members"] != roster or got["linked"] != others
                    or got["siblings"] != others)
                   and time.monotonic() < deadline):
                await asyncio.sleep(POLL)
                got = await observe(c)
        assert got["members"] == roster, (
            f"{name}'s swarm_status lists {names(got['members'], by_id)}, not "
            f"exactly {names(roster, by_id)}, {CONVERGE:.0f} s after the "
            "latecomer joined (roster sync regression)")
        assert got["siblings"] == others, (
            f"{name}'s list_siblings is {names(got['siblings'], by_id)}, not "
            f"exactly {names(others, by_id)}")
        assert got["linked"] == others, (
            f"{name}'s swarm_status marks {names(got['linked'], by_id)} "
            f"linked, not exactly {names(others, by_id)}")

    print("oracle: the join through node2 waited and the User's answer there "
          "signed nothing; the answer on node1 admitted the latecomer; all three "
          "nodes list exactly node1, node2 and the latecomer")


asyncio.run(main())
