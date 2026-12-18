#!/usr/bin/env python3
"""Oracle: a node that joins the User's swarm meets the two members in stealth through nearby.

The reflector's join through node1 returned node1's membership of the
reflector, and before it neither node1 nor node2 listed the reflector.
Afterwards node1 and the reflector list each other linked and node2 and the
reflector list each other. node1 and node2 each acted on a PeerSeen of the
reflector, which they cached unowned before its join: the user of a cached
node changed. Each logged what its user module did with a member seen nearby:
it was linked, it was not yet listed, or the wake of its link task, `sibling …
is nearby at …, linking now`. Both broadcast stealth: node1's and node2's
entry of the reflector carry a stealth hint and no public profile, and so does
the reflector's entry of node1, which the reflector verifies at node1's next
periodic status after the join (astral-docs protocols/nearby/README.md,
status processing step 4). No node stores a mode other than stealth or none.

why any of the three lines: node2 follows node1's SwarmState and links a
member it lists, so whether it lists the reflector, or holds a link with it,
when the reflector's first stealth status arrives is a race the oracle does
not judge.

why node1 issues the membership: node1 holds the manager role from
user.bootstrap (nearby-adopt) and the reflector joins through it for no power, so the
carrier node proposes and signs the membership itself and answers as the node
(proposeJoin, mod/user/src/join_filing.go); node1's own contract, the User's,
roots it.
"""
import re

from lib import nearby
from lib.sessionio import load

# mod/user/src/peer_seen.go onPeerSeen: every line it logs for another node of
# the User that is not expelled; the last is the wake of a member's link task
ACTED = re.compile(r"nearby peer ([0-9a-f]{66}) is (?:not a swarm member|a linked sibling)$"
                   r"|sibling ([0-9a-f]{66}) is nearby at \S+, linking now$")


def check_join(f: dict, ids: dict) -> None:
    j = f["joined"]
    assert (j["issuer"], j["subject"]) == (ids["node1"], ids["reflector"]), (
        f"the reflector's join returned a membership from {j['issuer']} to {j['subject']}; "
        f"want node1 {ids['node1']} of the User {f['user']} to the reflector")
    for k in ("node1", "node2"):
        b = f["before"][k]
        assert b is not None and ids["reflector"] not in b, (
            f"{k} listed the reflector before its join: {b}")


def check_met(f: dict, ids: dict) -> None:
    a = f["after"]
    r, n1, n2 = ids["reflector"], ids["node1"], ids["node2"]
    assert f["met"], (
        f"within {f['converged']}s: node1 lists the reflector "
        f"{(a['node1'] or {}).get(r, 'not at all')} (linked?), the reflector "
        f"lists node1 {(a['reflector'] or {}).get(n1, 'not at all')}, node2 "
        f"{'lists' if r in (a['node2'] or {}) else 'does not list'} the reflector, "
        f"the reflector {'lists' if n2 in (a['reflector'] or {}) else 'does not list'} node2; "
        f"nearby lines: {f['log']}")


def check_user_change(f: dict, ids: dict) -> None:
    """node1 and node2 cached the reflector unowned; its join alone must reach their user module."""
    for k in ("node1", "node2"):
        acted = {next(g for g in m.groups() if g) for e in f["log"][k]
                 if (m := ACTED.search(e["text"]))}
        assert ids["reflector"] in acted, (
            f"{k} logged no nearby step for the reflector after its join: nearby "
            "emitted no PeerSeen when the user of its cached entry changed; "
            f"lines: {f['log'][k]} (record {f['taps'][k]})")


def check_stealth(f: dict) -> None:
    assert f.get("recognised") is not None, (
        "the reflector verified no status of node1 other than the one it held at the join "
        f"within the driver's wait (converged={f['converged']}); held: {f.get('reflector_held_node1')}")
    for name, s in f["entries"].items():
        assert s is not None, (
            f"{name}: no verified entry within the driver's wait; the pair never recognised "
            f"each other (recognised={f.get('recognised')}, converged={f['converged']})")
        assert nearby.HINT in s["types"] and nearby.PROFILE not in s["types"], (
            f"{name}: the status carries {s['types']}; a stealth node sends a "
            "stealth hint and no public profile")
    for k, m in f["modes"].items():
        assert m in (None, nearby.STEALTH), f"{k} stores nearby mode {m}; the test wants stealth"


def main():
    doc = load()
    ids = {k: doc["nodes"][k]["identity"] for k in ("node1", "node2", "reflector")}
    f = doc["facts"]["nearby_stealth"]
    assert f["user"] == doc["facts"]["nearby_user"]["identity"], "the driver joined for another User"

    check_join(f, ids)
    check_met(f, ids)
    check_user_change(f, ids)
    check_stealth(f)
    print(f"oracle: the reflector joined through node1 and met node1 and node2 in "
          f"stealth within {f['converged']}s")


main()
