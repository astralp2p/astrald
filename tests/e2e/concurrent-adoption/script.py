#!/usr/bin/env python3
"""Driver: a fresh node joins four Users' swarms at once, five times over.

Each `cadu` node is claimed by a User of its own with a token-less
`user.bootstrap`. Each round takes the next fresh `cadp` node (the prize): it
learns every adopter's endpoint and calls `user.join` through each of the four
at once. Each adopter, as the carrier, files a join request of the prize and
proposes the prize's membership in its own User's swarm, and the prize signs
all four proposals. Once every carrier holds the prize's signature, the four
Users answer at the same moment, each on its own node, so four memberships
reach the prize's claim() together. The driver records each answer, with its
start and end time, as the `rounds` fact; the oracle judges and reads the
final state itself.

why a fresh prize per round: a claimed node stays claimed, so a race repeats
only on a node no round has touched.
why the signatures first: the User's answer is refused until the carrier holds
the joiner's signature (lib/joinreq.py NOT_YET), and an answer that retried
would reach claim() after the others.
"""
import asyncio
import time

import astral

from lib import joinreq, jsonops, swarm
from lib.sessionio import load, write_facts

ADOPTERS = ("cadu1", "cadu2", "cadu3", "cadu4")
PRIZES = ("cadp1", "cadp2", "cadp3", "cadp4", "cadp5")
# why: the bound of every wait of a round; the join of a prize that nobody
# answers waits for an hour (user.RequestTimeout).
HANG = 60.0


async def claim(node: dict) -> dict:
    """A User of its own claims the node; its identity and token."""
    async with await astral.connect(node["endpoint"]) as anon:
        boot = await anon.user.bootstrap(None)
    return {"user_id": str(boot.identity), "user_token": str(boot.token)}


async def open_join(prize: dict, adopter: dict) -> dict:
    """The prize's `user.join` through the adopter: the membership it answers,
    or `jsonops.OpError` with the refusal."""
    qs = f"user.join?node={adopter['identity']}&out=json"
    async with await astral.connect(prize["endpoint"], token=prize["token"]) as c:
        return await jsonops.value(c, qs)


async def signed(adopter: dict, prize_id: str, join: asyncio.Future) -> None:
    """Wait until the adopter holds the prize's signature on the membership it
    proposed: the User's answer is then the one step left to the claim."""
    deadline = time.monotonic() + HANG
    async with await astral.connect(adopter["endpoint"], token=adopter["token"]) as c:
        while not await joinreq.signatures(c, prize_id):
            if join.done():
                raise SystemExit(f"driver: the join through {adopter['identity'][:16]}… "
                                 f"ended before the prize signed: {join.exception()!r}")
            if time.monotonic() >= deadline:
                raise SystemExit(f"driver: {prize_id[:16]}… did not sign its proposal "
                                 f"on {adopter['identity'][:16]}… within {HANG:.0f} s")
            await asyncio.sleep(joinreq.POLL)


async def contract_id(adopter: dict, user: dict, membership: dict) -> str:
    """The object ID of the signed membership, as the node computes it.

    why the node: the JSON form carries no ID, and a typed read of the contract
    needs astral-py's declaration to match astrald's. objects.store is
    idempotent, and the prize stored this very object when it claimed.
    """
    body = {"Type": "mod.auth.signed_contract", "Object": membership}
    async with await astral.connect(adopter["endpoint"], token=user["user_token"]) as c:
        (stored,) = await jsonops.stream(c, "objects.store?in=json&out=json",
                                         body=body, eos=True)
    return stored["Object"]


async def contend(prize: dict, adopter: dict, user: dict, join: asyncio.Future,
                  t0: float) -> dict:
    """One User's answer, and the prize's join through its node: the
    membership, or the refusal, and when it started and ended."""
    start = time.monotonic() - t0
    try:
        await joinreq.answer_join(adopter, user["user_token"], prize["identity"], window=HANG)
        membership = await asyncio.wait_for(join, HANG)
        answer = {"outcome": "answered", "message": await contract_id(adopter, user, membership)}
    except jsonops.OpError as e:
        answer = {"outcome": "refused", "message": str(e)}
    except Exception as e:  # noqa: BLE001 — recorded, the oracle rejects it
        answer = {"outcome": "failed", "message": f"{type(e).__name__}: {e}"}
    answer["start_ms"] = round(start * 1000, 1)
    answer["end_ms"] = round((time.monotonic() - t0) * 1000, 1)
    return answer


async def race(nodes: dict, adopters: dict, prize_name: str) -> dict:
    """The prize joins through every adopter, then all four Users answer."""
    prize = nodes[prize_name]
    await asyncio.gather(*(swarm.link(prize, nodes[a]) for a in ADOPTERS))
    joins = {a: asyncio.ensure_future(open_join(prize, nodes[a])) for a in ADOPTERS}
    try:
        await asyncio.gather(*(signed(nodes[a], prize["identity"], joins[a]) for a in ADOPTERS))
        t0 = time.monotonic()
        answers = await asyncio.gather(
            *(contend(prize, nodes[a], adopters[a], joins[a], t0) for a in ADOPTERS))
    finally:
        for join in joins.values():
            join.cancel()
        await asyncio.gather(*joins.values(), return_exceptions=True)
    return {"prize": prize_name, "answers": dict(zip(ADOPTERS, answers))}


async def main():
    nodes = load()["nodes"]
    claims = await asyncio.gather(*(claim(nodes[a]) for a in ADOPTERS))
    adopters = dict(zip(ADOPTERS, claims))

    rounds = []
    for prize in PRIZES:
        r = await race(nodes, adopters, prize)
        rounds.append(r)
        for a, ans in r["answers"].items():
            print(f"driver: {prize} <- {a}: {ans['outcome']} {ans['message']} "
                  f"[{ans['start_ms']}..{ans['end_ms']} ms]")

    write_facts({"adopters": adopters, "rounds": rounds})


asyncio.run(main())
