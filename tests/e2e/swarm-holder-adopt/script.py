#!/usr/bin/env python3
"""Driver: a ManageSwarm holder brings a node in with its node key.

ha-u claims itself for a User made from new words (user.bootstrap), so it
holds the User's key. ha-a claims itself from the same words, which gives it
the three contracts of a claim, ManageSwarmAction among them, and the User on
ha-u introduces it (lib/swarm.py `introduce`). ha-b joins through ha-u as a
plain member, the User answering on ha-u (lib/swarm.py `admit`). Then:

1. ha-a's node token calls user.adopt on ha-a for ha-c (lib/swarm.py
   `adopt`), and the driver records the Membership it answers and, polled
   until each lists ha-c or WINDOW passes, the roster of each node;
3. ha-b calls user.carry_join on ha-a over the link, an app registered on
   ha-a calls user.adopt there, and ha-b's node token sends user.adopt to
   ha-a over the link; the driver records the contracts the carry streamed,
   the Memberships of ha-b that ha-a issued in ha-a's set, and each refusal;
4. the User on ha-u expels ha-a.

The driver acts and judges nothing: it records each outcome
(`holder_adopt`), and the oracle reads the state after the ban itself.

why a restore from the words: no op gives a member a management contract
after it joined (user.grant: pending operator decision), so a claim is the
one way a node holds ManageSwarmAction. It also puts the User's key on ha-a;
the adoption goes out with ha-a's node token, never as the User.
why no step 2: a depth-2 holder needs user.grant; the unit tests hold the
chain of three node-issued links.
why ha-c in the refusals: user.adopt asks AdoptNodeAction, and refuses a
network origin, before it reads whether the node is a member.
why jsonops for the carry and the call over the link: astral-py binds no
user.carry_join, and lib/swarm.py `adopt` routes no target.
"""
import asyncio
import time

import astral
from astral.api.bip137sig import mnemonic_local, new_entropy_local
from astral.errors import AstralError

from lib import joinreq, jsonops
from lib.registration import register
from lib.sessionio import load, write_facts
from lib.swarm import admit, adopt, introduce, link

# why a minute: a join and a sync each take a moment; a minute is the join
# scenarios' own deadline (lib/swarm.py).
WINDOW = 60.0
# why: a carry of a member ends at once, and a refusal comes before any wait.
DEADLINE = 30.0
POLL = 0.5


async def attempt(coro) -> dict:
    """One call as it came back: its answer, or the refusal's text."""
    try:
        return {"refused": False, "answer": await asyncio.wait_for(coro, DEADLINE)}
    except (AstralError, jsonops.OpError, asyncio.TimeoutError) as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"[:300]}


async def roster(node: dict) -> list:
    """The identities `node` lists with user.swarm_status, read with its own
    token."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return sorted(str(m.identity) for m in await c.user.swarm_status())


async def rosters_listing(nodes: dict, identity: str) -> dict:
    """The roster of each of `nodes` once all of them list `identity`, or
    once WINDOW passes."""
    deadline = time.monotonic() + WINDOW
    while True:
        got = {name: await roster(n) for name, n in nodes.items()}
        if all(identity in r for r in got.values()) or time.monotonic() >= deadline:
            return got
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    u, a, b, c = (doc["nodes"][n] for n in ("ha-u", "ha-a", "ha-b", "ha-c"))

    words = mnemonic_local(new_entropy_local(128))
    async with await astral.connect(u["endpoint"], token=u["token"]) as s:
        boot = await s.user.bootstrap(words)
    user_id, user_token = str(boot.identity), str(boot.token)
    async with await astral.connect(a["endpoint"], token=a["token"]) as s:
        await s.user.bootstrap(words)

    await link(u, a)
    await introduce(u, user_token, a["identity"])
    await link(u, b)
    await admit(u, b, user_token)

    # 1. ha-a's node token adopts ha-c
    await link(a, c)
    adopted = await adopt(a, a["token"], c)
    nodes = {"ha-u": u, "ha-a": a, "ha-b": b, "ha-c": c}
    rosters = await rosters_listing(nodes, c["identity"])
    print(f"driver: ha-a adopted ha-c with the Membership issued by "
          f"{adopted['Contract']['Issuer'][:16]}…")

    # 3. what a member, an app and a caller over the link get from ha-a
    await link(a, b)
    await rosters_listing({"ha-a": a}, b["identity"])
    async with await astral.connect(b["endpoint"], token=b["token"]) as s:
        carry = await attempt(jsonops.stream(s, "user.carry_join?out=json", target=a["identity"]))
    async with await astral.connect(a["endpoint"], token=a["token"]) as s:
        a_issued = await joinreq.memberships(s, b["identity"], a["identity"])
    async with await astral.connect(a["endpoint"]) as s:
        app = await register(s, "swarm-holder-adopt-app", timeout=WINDOW)
    app_adopt = await attempt(adopt(a, app["Token"], c))
    async with await astral.connect(b["endpoint"], token=b["token"]) as s:
        link_adopt = await attempt(jsonops.value(
            s, f"user.adopt?node={c['identity']}&out=json", target=a["identity"]))

    # 4. the User expels the holder
    async with await astral.connect(u["endpoint"], token=user_token) as s:
        await s.user.expel(a["identity"])

    write_facts({"holder_adopt": {
        "user": user_id, "adopted": adopted, "rosters": rosters, "carry": carry,
        "a_issued_b": a_issued, "app_adopt": app_adopt, "link_adopt": link_adopt}})
    for name, r in (("carry", carry), ("app adopt", app_adopt), ("adopt over the link", link_adopt)):
        print(f"driver: {name}: {'refused: ' + r['detail'] if r['refused'] else 'answered'}")
    print("driver: the User expelled ha-a")


asyncio.run(main())
