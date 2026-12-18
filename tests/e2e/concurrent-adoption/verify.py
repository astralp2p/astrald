"""Oracle: of Users answering one fresh node's joins at once, exactly one wins.

For every round the driver recorded, the oracle judges the answers and then
reads the final state itself, collecting every failure before it exits:

1. Answers: exactly one User's membership reached the prize. Every other
   join was refused `the node has an active contract` (claim() found the
   contract another claim set); a timeout, a transport failure or any other
   text is not a clean refusal.
2. One User on the prize: its `user.info`, read with its own token, is
   `claimed`, names the winner's node as its contract's issuer, and its
   `contract_id` is the contract
   the winner's join answered. The contract the prize serves to the winner's
   node (`user.contract`) is that same object, and the prize's log announces
   that one activation.
3. One swarm: within CONVERGE seconds the prize lists the winner's node and
   itself, and the winner lists the prize. At no poll, and for WINDOW seconds
   after, does the prize list a node of a losing User in `user.swarm_status`
   or `user.list_siblings`.

why the prize and not the losers' rosters: each User answered, so each loser's
carrier holds a membership of the prize that the prize refused (claim-race,
"Not checked"), and its roster may list the prize. The claim is the invariant:
the prize keeps one User.

why the winner's node issues the prize's contract: each adopter holds the
manager role from user.bootstrap and the prize joins for no power, so each
carrier node proposes the membership itself and approves it with its node key
(proposeJoin, mod/user/src/join_filing.go); the adopter's own contract, its
User's, roots it.

why the final state and not only the answers: without the lock around the
claim two memberships could both be taken, and the prize would keep whichever
it set last, so an adopter could hold a node that holds another User.
"""
import asyncio
import contextlib
import re
import time

import astral
from astral.objectid import object_id

from lib import nodefs
from lib.sessionio import load

LOST = "the node has an active contract"
CONVERGE = 30.0
WINDOW = 5.0
POLL = 1.0
DEADLINE = 15.0
ANSI = re.compile(r"\x1b\[[0-9;]*m")
# the prize's log line for each contract it set active
ACTIVATED = "[user] hello, "


def judge_answers(prize: str, answers: dict) -> tuple[str | None, list]:
    """The winning adopter, and what is wrong with the answers."""
    won = [a for a, ans in answers.items() if ans["outcome"] == "answered"]
    bad = []
    if len(won) != 1:
        ids = {a: answers[a]["message"] for a in won}
        bad.append(f"{prize}: {len(won)} joins won, not exactly 1: {ids}")
    for a, ans in answers.items():
        if a in won:
            continue
        if ans["outcome"] != "refused" or ans["message"] != LOST:
            bad.append(f"{prize} <- {a}: want a refusal {LOST!r}, got "
                       f"{ans['outcome']} {ans['message']!r}")
    return (won[0] if len(won) == 1 else None), bad


async def members(c) -> set:
    return {str(m.identity) for m in await c.user.swarm_status()
            if m.identity is not None}


async def siblings(c) -> set:
    return {str(i) for i in await c.user.list_siblings()}


async def judge_prize(nodes, adopters, rnd, winner) -> list:
    """The prize names one User, the winner's, under the winner's contract."""
    prize = nodes[rnd["prize"]]
    want = rnd["answers"][winner]["message"] if winner else None
    bad = []
    async with await astral.connect(prize["endpoint"], token=prize["token"]) as c:
        info = await asyncio.wait_for(c.user.info(), DEADLINE)
    held = str(info.contract_id) if info.contract_id else None
    if info.state != "claimed":
        bad.append(f"{rnd['prize']}: state {info.state!r}, not 'claimed'")
    if winner is None:
        return bad + [f"{rnd['prize']}: holds contract {held} of User "
                      f"{info.user_id}"]
    # note: user_id is the issuer of the active contract (astral-py).
    if str(info.user_id) != nodes[winner]["identity"]:
        bad.append(f"{rnd['prize']}: user.info names issuer {info.user_id}, "
                   f"not the winner {winner} {nodes[winner]['identity']} "
                   f"of User {adopters[winner]['user_id']}")
    if held != want:
        bad.append(f"{rnd['prize']}: user.info contract_id {held}, not the "
                   f"contract {winner} was answered, {want}")
    w = nodes[winner]
    async with await astral.connect(w["endpoint"], token=w["token"]) as c:
        served = await asyncio.wait_for(
            c.user.contract(target=prize["identity"]), DEADLINE)
    if str(object_id(served)) != want:
        bad.append(f"{rnd['prize']}: serves contract {object_id(served)} to "
                   f"{winner}, not {want}")
    log = activations(prize)
    if log is not None and len(log) != 1:
        bad.append(f"{rnd['prize']}: the node activated {len(log)} contracts, "
                   f"want one: {log}")
    return bad


async def judge_swarms(nodes, adopters, rnd, winner) -> list:
    """The prize and the winner converge on one swarm; the prize never lists a
    node of a losing User."""
    prize = nodes[rnd["prize"]]
    pid = prize["identity"]
    # why: with no single winner every adopter is judged as a loser
    foreign = {nodes[a]["identity"] for a in rnd["answers"] if a != winner}
    async with contextlib.AsyncExitStack() as stack:
        async def conn(node, token):
            return await stack.enter_async_context(
                await astral.connect(node["endpoint"], token=token))
        pc = await conn(prize, prize["token"])
        wc = await conn(nodes[winner], adopters[winner]["user_token"]) if winner else None

        async def leaks() -> list:
            listed = await members(pc) | await siblings(pc)
            return [f"{rnd['prize']}: its swarm lists {n}, a node of a losing User"
                    for n in sorted(listed & foreign)]

        async def missing() -> list:
            if winner is None:
                return []
            out = []
            held = await members(pc)
            for n in (nodes[winner]["identity"], pid):
                if n not in held:
                    out.append(f"{rnd['prize']}: its swarm_status lacks {n}")
            if pid not in await members(wc):
                out.append(f"{rnd['prize']}: winner {winner}'s swarm_status lacks it")
            return out

        deadline = time.monotonic() + CONVERGE
        while True:
            leaked = await leaks()
            if leaked:
                return leaked
            gaps = await missing()
            if not gaps or time.monotonic() > deadline:
                break
            await asyncio.sleep(POLL)
        if gaps:
            return [f"after {CONVERGE:.0f}s: {m}" for m in gaps]
        end = time.monotonic() + WINDOW
        while time.monotonic() < end:
            await asyncio.sleep(POLL)
            leaked = await leaks()
            if leaked:
                return leaked
    return []


def activations(node: dict) -> list | None:
    """The node's log lines for each contract it set active; None when the log
    cannot be read."""
    try:
        text = ANSI.sub("", nodefs.log(node))
    except (nodefs.NodeFSError, OSError):
        return None
    return [ln.strip() for ln in text.splitlines() if ACTIVATED in ln]


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    adopters, rounds = facts["adopters"], facts["rounds"]
    users = {a["user_id"] for a in adopters.values()}
    assert len(users) == len(adopters), "two adopters share a User"
    assert rounds, "the driver ran no round"

    judged = [(rnd, *judge_answers(rnd["prize"], rnd["answers"]))
              for rnd in rounds]
    failures = []
    for rnd, winner, bad in judged:
        bad += await judge_prize(nodes, adopters, rnd, winner)
        bad += await judge_swarms(nodes, adopters, rnd, winner)
        if bad:
            log = activations(nodes[rnd["prize"]])
            bad.append(f"{rnd['prize']} log, each activation: {log}")
        failures += bad
        print(f"oracle: {rnd['prize']}: winner {winner}, "
              f"{'red' if bad else 'green'}")

    if failures:
        raise SystemExit("oracle: " + "; ".join(failures))
    print(f"oracle: {len(rounds)} races, each won by exactly one User; losers "
          "refused cleanly and no prize lists a losing User's node")


asyncio.run(main())
