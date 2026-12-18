#!/usr/bin/env python3
"""Oracle: node2 and the reflector join node1's swarm: node2 found through nearby, the reflector with one member endpoint.

From the `forms_and_finds` fact (times from the start of node2's join):

- the reflector moved to its 10.78.0 address before the joins;
- user.bootstrap claimed node1, and node1 and node2 shared no link just
  before node2's join (a node not of the user is never contacted,
  mod/user/src/peer_seen.go);
- node2's join through node1, with no endpoint given, and the reflector's,
  with node1's endpoint alone, each returned node1's membership naming the
  joiner (astral-docs protocols/user/ops/user.join.md): node1 holds the
  manager role from user.bootstrap and both join through it for no power, so
  the carrier node proposes and signs the membership itself (proposeJoin,
  mod/user/src/join_filing.go), and node1's own contract, the User's, roots
  it;
- the reflector shared a link with node1 within NODE1_WITHIN s of its join's
  end and with node2 within NODE2_WITHIN s of it, with no endpoint of node2
  given (protocols/nodes/README.md, Endpoint exchange in the local swarm: a
  member the local swarm lists for the first time has its endpoints pulled
  from a linked member, each pull bounded to 20 s);
- no node lists a `172.17.0.0/16` or `fe80::/10` endpoint for any node,
  itself included, and no link has an end in either range
  (protocols/nodes/README.md, Announcing a change: "A node never advertises
  an IPv6 link-local address"; the spec is silent on container bridges, the
  code drops their addresses, mod/ip/src/module.go LocalIPs and
  mod/ip/src/advertisable.go);
- every node's user.swarm_status lists exactly the three, the other two
  linked.
"""
import ipaddress

from lib.sessionio import load

ROLES = ("node1", "node2", "reflector")
# why: the join rides the reflector's own link to node1, so the link stands
# when the join ends; the bound leaves slack for the poll and a guest stall
NODE1_WITHIN = 30.0
# why: the SwarmState follow, one 20 s pull of node2's endpoints from node1,
# and the dial
NODE2_WITHIN = 60.0
BANNED = (ipaddress.ip_network("172.17.0.0/16"), ipaddress.ip_network("fe80::/10"))


def banned(endpoint) -> bool:
    if not isinstance(endpoint, str):
        return False
    host = endpoint.split(":", 1)[-1].rsplit(":", 1)[0].strip("[]").split("%")[0]
    try:
        ip = ipaddress.ip_address(host)
    except ValueError:
        return False
    return any(ip.version == n.version and ip in n for n in BANNED)


def check_joins(f: dict, ids: dict) -> None:
    assert f["moved"]["moved"], (
        f"the reflector never held {f['target']}: {f['moved']['addrs']}")
    assert f["before"] == [], f"node1 and node2 shared links {f['before']} before node2's join"
    for k in ("node2", "reflector"):
        j = f["join"][k]
        assert (j["issuer"], j["subject"]) == (ids["node1"], ids[k]), (
            f"{k}'s join returned a membership from {j['issuer']} to {j['subject']}; "
            f"want node1 {ids['node1']} of the User {f['user']} to {k}")


def check_links(f: dict) -> None:
    end, found = f["join"]["reflector"]["at"], f["found"]
    for peer, bound in (("node1", NODE1_WITHIN), ("node2", NODE2_WITHIN)):
        t = found[f"reflector-{peer}"]
        assert t is not None, f"the reflector shared no link with {peer} after its join"
        assert t - end <= bound, (
            f"the reflector linked to {peer} {t - end:.1f} s after its join ended; "
            f"want within {bound} s")
    print(f"oracle: the reflector's join ended at {end} s, and it linked {found}")


def check_clean(f: dict) -> None:
    for k in ROLES:
        for role, rows in f["endpoints"][k].items():
            assert isinstance(rows, list), f"{k} could not resolve {role}: {rows}"
            leaked = [e for e in rows if banned(e)]
            assert not leaked, f"{k} lists {role} at a bridge or link-local endpoint: {leaked}"
        bad = [link for link in f["links"][k]
               if banned(link["local_endpoint"]) or banned(link["remote_endpoint"])]
        assert not bad, f"{k} holds a link on a bridge or link-local address: {bad}"


def check_swarm(f: dict, ids: dict) -> None:
    want = set(ids.values())
    for k in ROLES:
        rows = f["swarm"][k]
        got = {m["identity"] for m in rows}
        assert got == want, f"{k}'s swarm_status lists {sorted(got)}; want the three {sorted(want)}"
        unlinked = [m["identity"] for m in rows if m["identity"] != ids[k] and not m["linked"]]
        assert not unlinked, f"{k}'s swarm_status lists {unlinked} unlinked"


def main():
    doc = load()
    ids = {k: doc["nodes"][k]["identity"] for k in ROLES}
    f = doc["facts"]["forms_and_finds"]
    check_joins(f, ids)
    check_links(f)
    check_clean(f)
    check_swarm(f, ids)
    print("oracle: one swarm of three; no bridge or link-local endpoint")


main()
