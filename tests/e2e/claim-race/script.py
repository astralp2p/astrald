#!/usr/bin/env python3
"""Driver: many distinct Users claim one fresh node at the same instant.

Each node of the roster is one round (ROUNDS). On a fresh node the driver
makes CONTENDERS claims. A contender claims with user.bootstrap, which derives
the key of its own User from new BIP-39 words and signs inside the op, or with
user.join, which asks the carrier, a node of another User, to carry the
join and waits for that User's answer. Both ops end in the user module's
claim(), the check-and-set its lock makes one transition.

The race: every contender's query is opened first, so every op has passed its
own "node already claimed" check and waits: a bootstrap for its body, the join
for the User's answer. After SETTLE seconds the bodies go out together and the
User answers, and every claim reaches claim() while the node is still
unclaimed. Each answer is recorded as it arrives: a win, a refusal with the
node's text, a hang past HANG seconds, or a transport error.

After the race, two late claims reach the claimed node, one through each op.
A late query is read before its body is sent: on a claimed node each op
answers before it reads, and words sent to a closed query reset the
connection (bootstrap-user-op).

The driver judges nothing; verify.py reads each node's state itself.

why the node's token: user.bootstrap and user.join admit the node itself or
the manager (mod/user/src/op_bootstrap.go isNodeOrManager).
why one join at most per node: a node joins a swarm once, and a second call
through the same carrier reattaches to the same request, so it would race
the User against itself.
"""
import asyncio
import json
import sys
import time

import astral
from astral.api.bip137sig import mnemonic_local, new_entropy_local, seed_local
from astral.api.crypto import public_key_to_identity
from astral.errors import AstralError, QueryTimeout, RemoteError
from astral.primitives import String16

from lib import claim, joinreq, jsonops, swarm
from lib.sessionio import load, write_facts

BOOTSTRAP, JOIN = "user.bootstrap", "user.join"
CONTENDERS = 12
# The node whose User answers the join, claimed once before the first round.
CARRIER = "race-carrier"
# The claim op of each contender, per round. A round of bootstraps races their
# claims against each other in claim(). A mixed round adds the join of a node
# to the swarm of the carrier's User: its claim arrives when that User's answer
# has travelled, and the bootstraps still deriving then fail the claim rule in
# signClaim before claim().
ROUNDS = {
    "race1": [BOOTSTRAP] * CONTENDERS,
    "race2": [BOOTSTRAP] * CONTENDERS,
    "race3": [JOIN] + [BOOTSTRAP] * (CONTENDERS - 1),
    "race4": [JOIN] + [BOOTSTRAP] * (CONTENDERS - 1),
}
PATH = "m/1791'/0'/0'/0/0"
# Seconds between the last query opening and the bodies going out: every op
# has then passed its own claimed check and waits on its body.
SETTLE = 0.5
# Seconds a contender waits for its answer before it counts as a hang.
HANG = 30.0
# Seconds a late claim waits for the refusal the op answers before it reads.
EARLY = 5.0


class User:
    """A claim's User: its identity, and the body its op reads, if any."""

    def __init__(self, identity: str, op: str, body=None):
        self.identity = identity
        self.op = op
        self.body = body


async def new_user(c, op: str, carrier: dict) -> User:
    """The User of one claim: a join is the carrier's User's, a bootstrap a
    User made from new words."""
    if op == JOIN:
        return User(carrier["user"], op)
    words = mnemonic_local(new_entropy_local(128))
    key = await c.bip137sig.derive_key(seed_local(words), path=PATH)
    uid = str(public_key_to_identity(await c.crypto.public_key(key)))
    return User(uid, op, String16(" ".join(words)))


def join_query(carrier: dict) -> str:
    return f"{JOIN}?node={carrier['node']['identity']}&out=json"


def outcome(user: User, kind: str, detail: str, token: bool = False,
            elapsed: float = 0.0) -> dict:
    """One claim's record. `token` says whether the answer carried one; the
    token itself stays out of the facts."""
    return {"user": user.identity, "op": user.op, "outcome": kind,
            "detail": detail, "token": token, "elapsed": round(elapsed, 3)}


async def contend(c, user: User, opened: asyncio.Queue, go: asyncio.Event) -> dict:
    """One bootstrap: open the claim, wait for the start, send, read."""
    async with c.stream(user.op) as s:
        await opened.put(user.identity)
        await go.wait()
        t0 = time.monotonic()
        try:
            await s.send(user.body, timeout=HANG)
            answer = await s.first(timeout=HANG)
        except RemoteError as e:
            return outcome(user, "refused", e.message,
                           elapsed=time.monotonic() - t0)
        except QueryTimeout as e:
            return outcome(user, "hang", f"{type(e).__name__}: {e}",
                           elapsed=time.monotonic() - t0)
        except (AstralError, ConnectionError, OSError) as e:
            return outcome(user, "error", f"{type(e).__name__}: {e}",
                           elapsed=time.monotonic() - t0)
        if answer is None:
            return outcome(user, "error", "the stream ended without an answer",
                           elapsed=time.monotonic() - t0)
        return outcome(user, "won", type(answer).__name__,
                       token=bool(getattr(answer, "token", "")),
                       elapsed=time.monotonic() - t0)


async def contend_join(c, user: User, opened: asyncio.Queue, go: asyncio.Event,
                       node: dict, carrier: dict) -> dict:
    """The join: open the call, wait for the start, then the carrier's User
    answers the request while the bootstraps send their words."""
    async with c.stream(join_query(carrier), raw=True) as s:
        await opened.put(user.identity)
        await go.wait()
        t0 = time.monotonic()
        answer = asyncio.ensure_future(joinreq.answer_join(
            carrier["node"], carrier["token"], node["identity"], window=HANG))
        try:
            raw = await asyncio.wait_for(s.read_bytes(), HANG)
        except asyncio.TimeoutError:
            return outcome(user, "hang", "no answer", elapsed=time.monotonic() - t0)
        except (AstralError, ConnectionError, OSError) as e:
            return outcome(user, "error", f"{type(e).__name__}: {e}",
                           elapsed=time.monotonic() - t0)
        finally:
            answer.cancel()
            await asyncio.gather(answer, return_exceptions=True)
    elapsed = time.monotonic() - t0
    docs = [json.loads(line) for line in raw.decode().splitlines() if line.strip()]
    if not docs:
        return outcome(user, "error", "the stream ended without an answer", elapsed=elapsed)
    if docs[0]["Type"] == "error_message":
        return outcome(user, "refused", docs[0]["Object"], elapsed=elapsed)
    return outcome(user, "won", docs[0]["Type"], elapsed=elapsed)


async def proposal_signed(carrier: dict, joiner: str) -> None:
    """Wait until the carrier holds the joiner's signature on its membership:
    the User's answer is then the one step left to the claim.

    why wait: an answer sent before it is refused, and the driver would
    retry it half a second later, after the bootstraps had decided.
    """
    deadline = time.monotonic() + HANG
    node = carrier["node"]
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        while not await joinreq.signatures(c, joiner):
            if time.monotonic() >= deadline:
                raise SystemExit(f"driver: {joiner[:16]}… did not sign its proposal "
                                 f"on the carrier within {HANG}s")
            await asyncio.sleep(joinreq.POLL)


async def race(node: dict, users: list[User], carrier: dict) -> list[dict]:
    async with await astral.connect(node["endpoint"], token=node["token"],
                                    max_concurrency=None) as c:
        opened: asyncio.Queue = asyncio.Queue()
        go = asyncio.Event()
        tasks = [asyncio.create_task(
            contend_join(c, u, opened, go, node, carrier) if u.op == JOIN
            else contend(c, u, opened, go)) for u in users]
        for _ in users:
            got = asyncio.create_task(opened.get())
            done, _p = await asyncio.wait({got, *tasks}, timeout=HANG,
                                          return_when=asyncio.FIRST_COMPLETED)
            if got not in done:
                got.cancel()
                for t in done:
                    t.result()  # a contender that failed to open raises here
                raise SystemExit("driver: a claim query did not open within "
                                 f"{HANG}s")
        if any(u.op == JOIN for u in users):
            await proposal_signed(carrier, node["identity"])
        await asyncio.sleep(SETTLE)
        go.set()
        return list(await asyncio.gather(*tasks))


async def late_claim(c, user: User, carrier: dict) -> dict:
    """A claim on the claimed node: its answer is read before the body goes."""
    if user.op == JOIN:
        return await late_join(c, user, carrier)
    async with c.stream(user.op) as s:
        try:
            answer = await s.first(timeout=EARLY)
        except RemoteError as e:
            return outcome(user, "refused", e.message)
        except QueryTimeout:
            answer = None  # the op waits for its body: it did not refuse early
        except (AstralError, ConnectionError, OSError) as e:
            return outcome(user, "error", f"{type(e).__name__}: {e}")
        if answer is not None:
            return outcome(user, "won", type(answer).__name__)
        try:
            await s.send(user.body, timeout=HANG)
            answer = await s.first(timeout=HANG)
        except RemoteError as e:
            return outcome(user, "refused after reading", e.message)
        except (AstralError, ConnectionError, OSError) as e:
            return outcome(user, "error", f"{type(e).__name__}: {e}")
        if answer is None:
            return outcome(user, "error", "the stream ended without an answer")
        return outcome(user, "won", type(answer).__name__)


async def late_join(c, user: User, carrier: dict) -> dict:
    """A join on the claimed node: the op refuses it before it asks the carrier."""
    try:
        docs = await asyncio.wait_for(jsonops.call(c, join_query(carrier)), EARLY)
    except asyncio.TimeoutError:
        return outcome(user, "hang", f"no refusal within {EARLY}s")
    except (AstralError, ConnectionError, OSError) as e:
        return outcome(user, "error", f"{type(e).__name__}: {e}")
    if docs and docs[0]["Type"] == "error_message":
        return outcome(user, "refused", docs[0]["Object"])
    return outcome(user, "won", docs[0]["Type"] if docs else "nothing")


async def round_on(node: dict, ops: list[str], carrier: dict) -> dict:
    endpoint, token = node["endpoint"], node["token"]
    async with await astral.connect(endpoint, token=token) as c:
        state = (await c.user.info()).state
        if state == "claimed":
            sys.exit(f"driver: {node['identity'][:16]}… answers state "
                     f"{state!r}; claim-race needs a fresh node")
        users = [await new_user(c, op, carrier) for op in ops]
        late = [await new_user(c, op, carrier) for op in (BOOTSTRAP, JOIN)]
    if JOIN in ops:
        await swarm.link(node, carrier["node"])

    t0 = time.monotonic()
    results = await race(node, users, carrier)
    took = time.monotonic() - t0

    async with await astral.connect(endpoint, token=token) as c:
        late_results = [await late_claim(c, u, carrier) for u in late]

    return {"state_before": state, "race_seconds": round(took, 3),
            "contenders": results, "late": late_results}


async def main():
    nodes = load()["nodes"]
    node = nodes[CARRIER]
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        made = await claim.bootstrap(c)
    carrier = {"node": node, "user": made["Identity"], "token": made["Token"]}

    facts = {}
    for name, ops in ROUNDS.items():
        facts[name] = await round_on(nodes[name], ops, carrier)
        r = facts[name]
        won = [x for x in r["contenders"] if x["outcome"] == "won"]
        kinds = {}
        for x in r["contenders"]:
            kinds[x["outcome"]] = kinds.get(x["outcome"], 0) + 1
        print(f"driver: {name}: {kinds} in {r['race_seconds']}s; won by "
              + ", ".join(f"{x['user'][:16]}… via {x['op']}" for x in won)
              + "; late: " + ", ".join(f"{x['op']} {x['outcome']}"
                                       for x in r["late"]))
    write_facts({"claim_race": facts})


asyncio.run(main())
