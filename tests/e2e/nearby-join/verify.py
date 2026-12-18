#!/usr/bin/env python3
"""Oracle: a fresh node joins a Stealth swarm node on its LAN with user.join alone.

Before the join the reflector was unclaimed with a manager and resolved no
endpoint for node1, and node1 stores no nearby mode other than Stealth. The
manager's user.join through node1, which node1 answered, returned a contract
node1 issued to the reflector, and the reflector is claimed under it.

why node1 issues the reflector's contract: node1 holds the manager role from
user.bootstrap (nearby-adopt) and the reflector joins through it for no power,
so the carrier node proposes and signs the membership itself and answers as
the node (proposeJoin, mod/user/src/join_filing.go); node1's own contract, the
User's, roots it.
"""
from lib import nearby
from lib.sessionio import load

# why: the route wait is 3 s (mod/user/src/op_join.go joinWait); the rest is
# one link, the carry and the User's answer on a LAN
JOIN_BOUND = 30.0


def main():
    doc = load()
    n1, r = doc["nodes"]["node1"], doc["nodes"]["reflector"]
    user = doc["facts"]["nearby_user"]["identity"]
    f = doc["facts"]["nearby_join"]

    assert f["fresh"] == "fresh" and f["unclaimed"] == "unclaimed", (
        f"the reflector went {f['fresh']} → {f['unclaimed']}; want fresh → unclaimed")
    assert f["endpoints_before"] == [], (
        f"before the join the reflector resolved {f['endpoints_before']} for node1 after waiting "
        f"{f['stale_wait_seconds']} s for a stale entry to end; want none, so that only the join "
        "could find node1")
    if f["endpoints_stale"]:
        print(f"oracle: the reflector first resolved {f['endpoints_stale']} for node1 from an entry "
              f"cached before node1's claim; it ended after {f['stale_wait_seconds']} s")
    assert f["node1_mode"] in (None, nearby.STEALTH), (
        f"node1 stores nearby mode {f['node1_mode']}; the test wants Stealth")

    j = f["joined"]
    assert "error" not in j, (
        f"user.join toward the Stealth node1 failed after {f['join_seconds']}s: {j['error']}")
    assert j["issuer"] == n1["identity"], (
        f"the membership contract's issuer is {j['issuer']}, not node1 {n1['identity']} of the User {user}")
    assert j["subject"] == r["identity"], (
        f"the membership contract names {j['subject']}, not the reflector {r['identity']}")
    assert f["join_seconds"] < JOIN_BOUND, (
        f"user.join took {f['join_seconds']}s; want under {JOIN_BOUND:.0f}s")

    # note: "user" is the issuer of the active contract (astral-py user_id).
    a = f["after"]
    assert a["state"] == "claimed" and a["user"] == n1["identity"], (
        f"after the join the reflector is {a['state']} under {a['user']}; want claimed under "
        f"node1 {n1['identity']}")

    print(f"oracle: the fresh reflector joined node1's swarm with user.join alone in "
          f"{f['join_seconds']}s, with no endpoint before and nothing run on node1 "
          f"(node {n1['identity'][:12]}…)")


main()
