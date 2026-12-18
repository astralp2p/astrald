#!/usr/bin/env python3
"""Oracle: a fresh node joins a Stealth node of one User, on tcp 1801 and 1800, and both carry their ports sealed within two statuses.

node2's join through node1 returned node1's membership naming node2, and
just before node2's join neither held a link to the other. Within LINK_BOUND
seconds of node2's join both list one link to each other under the same id
and each holds a stealth status of the other, and every link either dialed
went to the other's LAN address on a port the other listens on, never 1791
or 1792. Each node's entry of the other carries a stealth hint and sealed
ports, and no public profile and no plain ports; no node stores a mode other
than Stealth or none. Each node resolves the other at its carried tcp and kcp
ports, and at no default port.

why node1 issues the membership: node1 holds the manager role from
user.bootstrap and node2 joins through it for no power, so the
carrier node proposes and signs the membership itself and answers as the node
(proposeJoin, mod/user/src/join_filing.go); node1's own contract, the User's,
roots it.
"""
import tomllib
from pathlib import Path

from lib import nearby
from lib.sessionio import load

# why: two status intervals of at most 95 s each (mod/nearby/src/send.go
# maxBroadcastInterval), and 10 s for the join's dial and the polls
LINK_BOUND = 2 * 95 + 10
CONFIG = tomllib.loads((Path(__file__).parent / "test.toml").read_text())["config"]
PAIRS = (("node1", "node2"), ("node2", "node1"))


def lan_ip(node: dict) -> str:
    """The address a peer dials node at: the host of its lan_endpoint."""
    return node["lan_endpoint"].split(":")[1]


def carried(node: str, nodes: dict) -> set:
    """The endpoints node listens on at its LAN address, as test.toml moves them."""
    ip, cfg = lan_ip(nodes[node]), CONFIG[node]
    return {f"tcp:{ip}:{cfg['tcp']['listen_port']}", f"kcp:{ip}:{cfg['kcp']['listen_port']}"}


def defaults(node: str, nodes: dict) -> set:
    ip = lan_ip(nodes[node])
    return {f"tcp:{ip}:1791", f"kcp:{ip}:1792"}


def check_join(f: dict, ids: dict) -> None:
    j = f["joined"]
    assert (j["issuer"], j["subject"]) == (ids["node1"], ids["node2"]), (
        f"node2's join returned a membership from {j['issuer']} to {j['subject']}; "
        f"want node1 {ids['node1']} of the User {f['user']} to node2")
    for k, other in PAIRS:
        assert f["before"][k] == [], (
            f"{k} held links to {other} before node2's join: {f['before'][k]}")


def check_link(f: dict) -> None:
    a, b = f["links"]["node1"], f["links"]["node2"]
    assert f["linked"], (
        f"node1 and node2 shared no link within {f['waited']}s of node2's join "
        f"(node1 holds {a}, node2 holds {b})")
    assert f["waited"] <= LINK_BOUND, (
        f"node1 and node2 linked and held each other's stealth status {f['waited']}s "
        f"after node2's join; want within two statuses, {LINK_BOUND}s")


def check_dials(f: dict, nodes: dict) -> None:
    """Every link either node dialed went to a port the other listens on."""
    for k, other in PAIRS:
        want = carried(other, nodes)
        for link in f["links"][k]:
            if not link["outbound"]:
                continue
            assert link["remote_endpoint"] in want, (
                f"{k} dialed its link {link['id']} to {other} at "
                f"{link['remote_endpoint']}; {other} listens at {sorted(want)}")


def check_stealth(f: dict) -> None:
    for k, other in PAIRS:
        s = f["entries"][k]
        assert s is not None, f"{k} holds no verified entry of {other}: it never recognised it"
        t = s["types"]
        assert nearby.HINT in t and nearby.PROFILE not in t, (
            f"{k}'s entry of {other} carries {t}; a Stealth node sends a stealth "
            "hint and no public profile")
        assert t.count(nearby.SEALED_PORTS) == 1 and nearby.LISTEN_PORTS not in t, (
            f"{k}'s entry of {other} carries {t}; a Stealth node off the default "
            "ports sends its ports sealed, once, and never plain")
    for k, m in f["modes"].items():
        assert m in (None, nearby.STEALTH), f"{k} stores nearby mode {m}; the test wants Stealth"


def check_endpoints(f: dict, nodes: dict) -> None:
    for k, other in PAIRS:
        eps = f["endpoints"][k]
        assert isinstance(eps, list), f"nodes.resolve_endpoints for {other} on {k} failed: {eps}"
        want = carried(other, nodes)
        assert want <= set(eps), (
            f"{k} resolves {other} at {eps}; want the unsealed ports {sorted(want)} among them")
        stale = defaults(other, nodes) & set(eps)
        assert not stale, f"{k} resolves {other} at default ports it does not listen on: {sorted(stale)}"


def main():
    doc = load()
    nodes = doc["nodes"]
    ids = {k: nodes[k]["identity"] for k in ("node1", "node2")}
    f = doc["facts"]["nearby_ports_meet"]

    check_join(f, ids)
    check_link(f)
    check_dials(f, nodes)
    check_stealth(f)
    check_endpoints(f, nodes)
    print(f"oracle: node2 (tcp 1801) joined node1 (tcp 1800), and both carried their "
          f"ports sealed {f['waited']}s after the join")


main()
