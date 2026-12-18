#!/usr/bin/env python3
"""Oracle: the unowned node2 joins node1, which listens on tcp 1800 and kcp 1810, through nearby alone.

node2's user.join through node1, which node1 answered, returned a contract
node1 issued to node2. Right after it node2 held at least one link it dialed
to node1, and every such link ends at node1's LAN address on tcp 1800 or kcp
1810, none on 1791 or 1792. node2 holds the contract, and each node lists the
other linked.

why node1 issues node2's contract: node1 holds the manager role from
user.bootstrap and node2 joins through it for no power, so the carrier node
proposes and signs the membership itself and answers as the node (proposeJoin,
mod/user/src/join_filing.go); node1's own contract, the User's, roots it.
"""
import asyncio
import time
import tomllib
from pathlib import Path

import astral

from lib.sessionio import load

# why a window: the roster and the link back reach both nodes asynchronously
# after the join (adopt-node's oracle waits the same way)
CONVERGE = 60.0
POLL = 1.0
CONFIG = tomllib.loads((Path(__file__).parent / "test.toml").read_text())["config"]
TCP, KCP = CONFIG["node1"]["tcp"]["listen_port"], CONFIG["node1"]["kcp"]["listen_port"]


def lan_ip(node: dict) -> str:
    """The address a peer dials node at: the host of its lan_endpoint."""
    return node["lan_endpoint"].split(":")[1]


def check_join(f: dict, n1: dict, n2: dict) -> None:
    j = f["joined"]
    assert "error" not in j, f"node2's user.join through node1 failed: {j['error']}"
    assert j["issuer"] == n1["identity"], f"the membership contract's issuer is {j['issuer']}, not node1"
    assert j["subject"] == n2["identity"], f"the membership contract names {j['subject']}, not node2"


def check_dial(f: dict, n1: dict) -> None:
    """Every link node2 dialed to node1 right after the join ends at a carried port."""
    dialed = [link for link in f["links_after"] if link["outbound"]]
    assert dialed, f"node2 held no link it dialed to node1 right after the join: {f['links_after']}"
    ip = lan_ip(n1)
    want = {f"tcp:{ip}:{TCP}", f"kcp:{ip}:{KCP}"}
    for link in dialed:
        assert link["remote_endpoint"] in want, (
            f"node2's link {link['id']} to node1 ends at {link['remote_endpoint']}; "
            f"want one of {sorted(want)}: the ports node1's status carries, and nothing at 1791 or 1792")


async def linked_to(node: dict, token: str, peer: str) -> bool:
    deadline = time.monotonic() + CONVERGE
    while True:
        async with await astral.connect(node["endpoint"], token=token) as c:
            members = await c.user.swarm_status()
        if any(str(m.identity) == peer and m.linked for m in members):
            return True
        if time.monotonic() >= deadline:
            return False
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    f = doc["facts"]["nearby_ports_adopt"]
    user = f["user"]

    check_join(f, n1, n2)
    check_dial(f, n1)

    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        info = await c.user.info()
    # note: user_id is the issuer of the active contract (astral-py).
    assert str(info.user_id) == n1["identity"], f"node2 holds a contract of {info.user_id}, not node1's"
    assert await linked_to(n1, user["token"], n2["identity"]), "node1 never listed node2 linked"
    assert await linked_to(n2, n2["token"], n1["identity"]), "node2 never listed node1 linked"

    print(f"oracle: node2 joined node1, which listens on tcp {TCP} and kcp {KCP}, dialing "
          f"{', '.join(link['remote_endpoint'] for link in f['links_after'] if link['outbound'])} "
          "through nearby alone, linked both ways")


asyncio.run(main())
