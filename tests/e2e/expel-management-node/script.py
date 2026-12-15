#!/usr/bin/env python3
"""Driver: a ManageSwarm node of the User is expelled, and acts on node1 anyway.

emn1 claims itself for a User made from new words (`user.bootstrap`), so it
holds the User's key. emn2 joins through emn1 with the manage_swarm power, and
emn3 with none, the User answering on emn1 each time (lib/swarm.py `admit`):
emn2 holds a Membership and a ManageSwarmAction contract the User's key
signed, and no AdminSwarm. Before the User answers emn3's join,
emn1's own node token tries to answer it and is refused: the right to answer a
join is the User's alone, as AdminSwarm is.

Controls first: with a token minted on emn1 for emn2's identity, the calls
the report names while emn2 is a member: `user.list_siblings` and
`user.list_expelled`, which every member is allowed, and `user.expel` naming
the User, which a ManageSwarmAction holder is refused.

Then the User on emn1 expels emn2, and the same three calls are made with the
same token, plus `user.expel` naming emn3. The token is local to emn1, so no
ban answer from emn2 can close a link under the calls and change their
outcome. emn1's roster and ban list are read after each.

The driver judges nothing; the oracle reads emn1's state itself.

why a token minted for emn2's identity on emn1: apphost.create_token hands
out a credential for any identity (expel-authority does the same), and a
caller with it is emn2 as far as emn1's authorizers can tell.
"""
import asyncio

import astral
from astral.api.bip137sig import mnemonic_local, new_entropy_local

from lib import joinreq
from lib.claim import MEMBER
from lib.sessionio import load, write_facts
from lib.swarm import admit, link

DEADLINE = 20
POWERS = "manage_swarm"


async def attempt(coro) -> dict:
    """One call as it came back: answered, or refused with its text."""
    try:
        v = await asyncio.wait_for(coro, DEADLINE)
    except Exception as e:  # noqa: BLE001 — every refusal is an outcome here
        return {"outcome": "refused", "detail": f"{type(e).__name__}: {e}"[:300]}
    return {"outcome": "answered", "detail": str(v)[:120]}


async def view(u) -> dict:
    """emn1's roster and ban list as the User reads them."""
    return {"roster": sorted(str(m.identity) for m in await u.user.swarm_status()),
            "bans": sorted(str(e.expulsion.subject)
                           for e in await u.user.list_expelled())}


def permits(contract: dict) -> list:
    """The actions a contract the User signed permits."""
    return [p["Action"] for p in contract["Contract"]["Permits"]]


async def power_permits(u, user_id: str, node: str, tries: int = 30) -> list:
    """The permits of the contracts other than its Membership that the User
    signed for `node` and emn1's SwarmState holds, once they are there.

    why the wait: the management contracts are assembled once the User's
    signatures are in the set, a moment after the join answers.
    """
    for _ in range(tries):
        held = [permits(c) for c in await joinreq.contracts(u, node, user_id)]
        if len(held) > 1:
            return sorted(p for p in held if p != [MEMBER])
        await asyncio.sleep(1)
    return []


async def swarm_has(u, identity: str, tries: int = 30) -> bool:
    for _ in range(tries):
        if identity in (await view(u))["roster"]:
            return True
        await asyncio.sleep(1)
    return False


async def calls(c, member: str, user_id: str) -> dict:
    """The calls of the report, as the session c, and a roster-changing one."""
    return {
        "list_expelled": await attempt(c.user.list_expelled()),
        "list_siblings": await attempt(c.user.list_siblings()),
        "expel_user": await attempt(c.user.expel(user_id)),
    }


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("emn1", "emn2", "emn3"))

    words = mnemonic_local(new_entropy_local(128))
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        boot = await c.user.bootstrap(words)
    user_id, user_token = str(boot.identity), str(boot.token)

    await link(n1, n2)
    await link(n1, n3)
    joined = await admit(n1, n2, user_token, powers=POWERS)
    async with await astral.connect(n1["endpoint"], token=user_token) as u:
        assert await swarm_has(u, n2["identity"]), "emn2 never joined emn1's swarm"
        granted = await power_permits(u, user_id, n2["identity"])
        node_answer = await attempt(admit(n1, n3, n1["token"]))
        node_answer["after"] = await view(u)
        # note: an answered join already put emn3 in the roster, and the
        # oracle names that regression, so the User's answer is skipped for it.
        if node_answer["outcome"] == "refused":
            await admit(n1, n3, user_token)
        assert await swarm_has(u, n3["identity"]), "emn3 never joined emn1's swarm"
        baseline = await view(u)

        async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
            member_token = (await c.apphost.create_token(n2["identity"])).token

        async with await astral.connect(n1["endpoint"], token=member_token) as m:
            controls = await calls(m, n2["identity"], user_id)

            await u.user.expel(n2["identity"])
            expelled = await view(u)

            refusals = {}
            probes = await calls(m, n2["identity"], user_id)
            probes["expel_member"] = await attempt(m.user.expel(n3["identity"]))
            for name, r in probes.items():
                r["after"] = await view(u)
                refusals[name] = r

    write_facts({"user_id": user_id, "member_permits": permits(joined), "power_permits": granted,
                 "node_answer": node_answer, "controls": controls,
                 "refusals": refusals, "baseline": baseline, "banned_id": n2["identity"],
                 "member_id": n3["identity"], "expelled": expelled})
    for name, r in {"emn1 node token answers a join": node_answer,
                    **{f"control {k}": v for k, v in controls.items()}, **refusals}.items():
        print(f"driver: {name}: {r['outcome']}: {r['detail']}")


asyncio.run(main())
