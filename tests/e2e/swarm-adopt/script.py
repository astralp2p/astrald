#!/usr/bin/env python3
"""Driver: the User adopts a fresh node on the node that holds the key, and a
fresh node on a member without it, where the adoption waits for the User.

node1 holds the User's key (bootstrap-user-software-key). The User calls
user.adopt on node1 for sa2, which answers the membership, and then again
for sa2, which node1 refuses. sa3 joins through node1, as every swarm
scenario's second node does (lib.swarm.admit), so it is a member without the
key. The User, with a token minted on sa3, calls user.adopt there for sa4;
sa4 signs its proposal and the call waits. Once sa3 holds sa4's signature,
the driver records what sa3 and sa4 hold while the call waits, then the
User answers the request on node1 (lib.joinreq.answer_join) and the call
returns the membership.

The driver acts and judges nothing: it records each outcome for the oracle.

why the token minted on sa3: a token is valid on the node that issued it, and
the adoption is the User's call there; sa3's own token would be sa3's call,
which on a member without ManageSwarmAction also waits for the User, but is
not the User's call this scenario judges.
"""
import asyncio
import time

import astral
from astral.errors import AstralError

from lib import joinreq
from lib.sessionio import load, write_facts
from lib.swarm import admit, adopt, link

# How long the driver waits for sa4's signature on sa3, polling every POLL s.
# why: sa4 signs its proposal within a second of the call on a quiet host; the
# rest is slack for a loaded one.
SIGNED_WAIT = 30.0
POLL = 0.5
# why: an adoption that should not end would end within this settle after sa4
# signed, and the snapshot then shows it.
SETTLE = 2.0


def membership(signed: dict) -> dict:
    return {"issuer": signed["Contract"]["Issuer"], "subject": signed["Contract"]["Subject"]}


async def refusal(call) -> str:
    """What the awaited `call` was refused with, or `answered`."""
    try:
        await call
    except AstralError as e:
        return f"refused: {type(e).__name__}: {e}"
    return "answered"


async def await_signature(n3: dict, n4: dict, adopting: asyncio.Future):
    """Return once sa3 holds sa4's signature on a proposal, or once
    `adopting` ended; raise once SIGNED_WAIT passes with neither."""
    deadline = time.monotonic() + SIGNED_WAIT
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        while not adopting.done():
            if await joinreq.signatures(c, n4["identity"]):
                return
            if time.monotonic() >= deadline:
                raise TimeoutError(f"sa3 held no signature of sa4 within {SIGNED_WAIT:.0f} s of the adoption")
            await asyncio.sleep(POLL)


async def waiting_view(n3: dict, n4: dict) -> dict:
    """What sa4 and sa3 hold while the User's call on sa3 waits."""
    async with await astral.connect(n4["endpoint"], token=n4["token"]) as c:
        state = (await c.user.info()).state
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        return {"sa4_state": state,
                "requests": await joinreq.join_requests(c, n4["identity"]),
                "sa4_signatures": len(await joinreq.signatures(c, n4["identity"]))}


async def main():
    doc = load()
    n1, n2, n3, n4 = (doc["nodes"][n] for n in ("node1", "sa2", "sa3", "sa4"))
    user_id, user_token = doc["facts"]["user_id"], doc["facts"]["user_token"]

    await link(n1, n2)
    adopted = membership(await adopt(n1, user_token, n2))
    print(f"driver: the User adopted sa2 on node1: {adopted['subject'][:16]}…")
    again = await refusal(adopt(n1, user_token, n2))
    print(f"driver: the User's second adoption of sa2: {again.rsplit(': ', 1)[-1]}")

    await link(n1, n3)
    await admit(n1, n3, user_token)
    await link(n3, n4)
    async with await astral.connect(n3["endpoint"], token=n3["token"]) as c:
        token3 = (await c.apphost.create_token(user_id)).token

    adopting = asyncio.ensure_future(adopt(n3, token3, n4))
    try:
        await await_signature(n3, n4, adopting)
        done, _ = await asyncio.wait({adopting}, timeout=SETTLE)
        waiting = {"ended": bool(done), **await waiting_view(n3, n4)}
        print(f"driver: the adoption through sa3 {'ended' if done else 'waits for the User'}")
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
