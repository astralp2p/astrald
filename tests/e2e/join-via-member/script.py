#!/usr/bin/env python3
"""Driver: a fresh node asks node2, a member without the User key, to carry its
join; nobody answers, the User's answer on node2 signs nothing, and the User's
answer on node1, which holds the key, admits it.

The driver acts and judges nothing. It records each answer, and what the three
nodes hold while the request waits, for the oracle.

Only the latecomer and node1 learn each other's endpoint, and the latecomer
learns node2's. node2 is never told where the latecomer accepts links, so
whatever node2 later knows of the latecomer came from the swarm.

why the User answers on node2 once: a member that does not hold the User's key
carries a join, and cannot complete it. The User answers there with a token the
driver mints on node2, and the answer reaches the signing of the membership
before it fails.

why joinreq.admit with a carrier: the request is filed on node2 and reaches
node1, the node that holds the key, through the sync, so the User's answer
waits on node1 until it sees the request.
"""
import asyncio

import astral

from lib import joinreq
from lib.sessionio import load, write_facts

# why: the join waits for the User, and the client that leaves keeps its request
# (join-pending-setup); the wait also lets a push that should not happen show.
DROP = 8
DEADLINE = 60
# why: the answer on node2 either refuses at once or finds no request, and a
# short window ends the second.
ANSWER_WINDOW = 15


def connect(node: dict, token: str | None = "node"):
    return astral.connect(node["endpoint"],
                          token=node["token"] if token == "node" else token)


async def endpoint(owner: dict, peer: dict) -> None:
    """`owner` learns the address a peer dials for `peer`."""
    async with await connect(owner) as c:
        await c.nodes.add_endpoint(peer["identity"], peer["lan_endpoint"],
                                   experimental=True)


async def answer_on(node: dict, user_id: str, latecomer: str) -> str:
    """The User answers the latecomer's request on `node`, with a token minted
    there; the text the node refused with, or `answered`."""
    async with await connect(node) as c:
        token = (await c.apphost.create_token(user_id)).token
    try:
        await joinreq.answer_join(node, token, latecomer, window=ANSWER_WINDOW)
    except Exception as e:  # noqa: BLE001 — recorded, the oracle judges it
        return str(e)
    return "answered"


async def snapshot(nodes: dict) -> dict:
    """The latecomer's state, each member's roster, and node2's requests of the
    latecomer, on their own tokens."""
    late = nodes["jvm-latecomer"]
    out = {"latecomer_state": "", "rosters": {}, "requests": []}
    async with await connect(late) as c:
        out["latecomer_state"] = (await c.user.info()).state
    for name in ("node1", "node2"):
        async with await connect(nodes[name]) as c:
            out["rosters"][name] = sorted(
                str(m.identity) for m in await c.user.swarm_status()
                if m.identity is not None)
    async with await connect(nodes["node2"]) as c:
        out["requests"] = await joinreq.join_requests(c, late["identity"])
    return out


async def main():
    doc = load()
    nodes = doc["nodes"]
    n1, n2, late = nodes["node1"], nodes["node2"], nodes["jvm-latecomer"]
    user_id, user_token = doc["facts"]["user_id"], doc["facts"]["user_token"]

    await endpoint(late, n1)
    await endpoint(late, n2)
    await endpoint(n1, late)

    ended = await joinreq.join_until(late, n2, DROP) is not None
    print(f"driver: join via node2 {'ended' if ended else 'waits for the User'}")
    refused = await answer_on(n2, user_id, late["identity"])
    print(f"driver: the User's answer on node2: {refused[:80]}")
    waiting = await snapshot(nodes)

    joined = await joinreq.admit(n1, user_token, late, DEADLINE, carrier=n2)
    contract = joined["Contract"]
    print(f"driver: the User answered on node1; {contract['Subject'][:16]}… joined")

    write_facts({"join_via_node2": {"ended": ended, "answer_on_node2": refused},
                 "waiting": waiting,
                 "answered": {"issuer": contract["Issuer"], "subject": contract["Subject"]}})


asyncio.run(main())
