#!/usr/bin/env python3
"""Driver: the User adopts a fresh node on the node that holds the key, and a
fresh node on a member without it, where the adoption waits for the User.

node1 holds the User's key (bootstrap-user-software-key). The User calls
user.adopt on node1 for node2, which answers the membership, and then again
for node2, which node1 refuses. node3 joins through node1, as every swarm
scenario's second node does (lib.swarm.admit), so it is a member without the
key. The User, with a token minted on node3, calls user.adopt there for node4;
node4 signs its proposal and the call waits. The driver records what node3 and
node4 hold while it waits, then the User answers the request on node1
(lib.joinreq.answer_join) and the call returns the membership.

The driver acts and judges nothing: it records each outcome for the oracle.

why the token minted on node3: a token is valid on the node that issued it, and
the adoption is the User's call there; node3's own token would be node3's call,
which holds no AdminSwarm action.
"""
import asyncio

import astral
from astral.errors import AstralError

from lib import joinreq
from lib.sessionio import load, write_facts
from lib.swarm import admit, adopt, link

# why: node4 signs its proposal within a second of the call; the rest is slack
# for a slow host, and the wait also lets an adoption that should not end show.
DROP = 8


def membership(signed: dict) -> dict:
    return {"issuer": signed["Contract"]["Issuer"], "subject": signed["Contract"]["Subject"]}


async def refusal(call) -> str:
    """What the awaited `call` was refused with, or `answered`."""
    try:
        await call
    except AstralError as e:
        return f"refused: {type(e).__name__}: {e}"
    return "answered"


async def waiting_view(n3: dict, n4: dict) -> dict:
    """What node4 and node3 hold while the User's call on node3 waits."""
    async with await astral.connect(n4["endpoint"], token=n4["token"]) as c:
        state = (await c.user.info()).state
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        return {"node4_state": state,
                "requests": await joinreq.join_requests(c, n4["identity"]),
                "node4_signatures": len(await joinreq.signatures(c, n4["identity"]))}


async def main():
    doc = load()
    n1, n2, n3, n4 = (doc["nodes"][n] for n in ("node1", "node2", "node3", "node4"))
    user_id, user_token = doc["facts"]["user_id"], doc["facts"]["user_token"]

    await link(n1, n2)
    adopted = membership(await adopt(n1, user_token, n2))
    print(f"driver: the User adopted node2 on node1: {adopted['subject'][:16]}…")
    again = await refusal(adopt(n1, user_token, n2))
    print(f"driver: the User's second adoption of node2: {again.rsplit(': ', 1)[-1]}")

    await link(n1, n3)
    await admit(n1, n3, user_token)
    await link(n3, n4)
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        token3 = (await c.apphost.create_token(user_id)).token

    adopting = asyncio.ensure_future(adopt(n3, token3, n4))
    try:
        done, _ = await asyncio.wait({adopting}, timeout=DROP)
        waiting = {"ended": bool(done), **await waiting_view(n3, n4)}
        print(f"driver: the adoption through node3 {'ended' if done else 'waits for the User'}")
        if not done:
            await joinreq.answer_join(n1, user_token, n4["identity"])
        answered = membership(await adopting)
    finally:
        adopting.cancel()
        await asyncio.gather(adopting, return_exceptions=True)
    print(f"driver: the User answered on node1; {answered['subject'][:16]}… joined")

    write_facts({"swarm_adopt": {"adopted": adopted, "again": again, "waiting": waiting,
                                 "answered": answered}})


asyncio.run(main())
