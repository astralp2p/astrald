#!/usr/bin/env python3
"""Driver: ask a claimed node to become another User's node, by every claiming op.

node1 belongs to the User bootstrap-user-software-key made. As node1 and then
as the User, the driver asks node1 to change owner: user.bootstrap with the
words of a second User B, user.bootstrap generating new words, and user.join.
It prints each answer and judges nothing: the oracle reads the node.

why those ops: they are the ops that write an active contract (op_bootstrap.go,
op_join.go), and each refuses a claimed node before it reads its input. astrald
has no op that imports a key into a claimed node; import-user-software-key
claims through user.bootstrap, covered here.

why a call made again when reset: a claimed node answers and closes without
reading the input, and a socket closed with that input unread resets the
connection in place of the answer (bootstrap-user-op does the same). A
refused call changes nothing, so it is made again.
"""
import asyncio

import astral
from astral.errors import AstralError, RemoteError

from lib.sessionio import load, write_facts

# why these words: the BIP-39 test vector with entropy zero, valid and not the
# words of any User a test makes.
RIVAL_WORDS = " ".join(["abandon"] * 11 + ["about"])
RESET_ATTEMPTS = 5
# why a stranger for join: the op refuses a claimed node before it reads node.
STRANGER = "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"


async def attempt(call) -> dict:
    """One call, made again while its connection is reset: whether the node
    refused it and as what, as the node's own text."""
    reset = ""
    for _ in range(RESET_ATTEMPTS):
        try:
            await call()
        except RemoteError as e:
            return {"refused": True, "error": "RemoteError", "text": e.message}
        except ConnectionError as e:
            reset = f"{type(e).__name__}: {e}"
            continue
        except AstralError as e:
            return {"refused": True, "error": type(e).__name__, "text": str(e)}
        return {"refused": False, "error": "", "text": "answered"}
    return {"refused": True, "error": "reset", "text": reset}


async def probes(c) -> dict:
    """Every claiming op, once, as the session c."""
    return {
        "bootstrap_words": await attempt(lambda: c.user.bootstrap(RIVAL_WORDS)),
        "bootstrap_generate": await attempt(lambda: c.user.bootstrap(None)),
        "join": await attempt(lambda: c.user.join(STRANGER)),
    }


async def main():
    doc = load()
    n1, facts = doc["nodes"]["node1"], doc["facts"]
    attempts = {}
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        attempts["node"] = await probes(c)
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        attempts["user"] = await probes(u)

    write_facts({})
    for caller, answers in attempts.items():
        for op, a in answers.items():
            print(f"driver: {op} as {caller}: "
                  f"{'refused' if a['refused'] else 'ANSWERED'} {a['text']}")


asyncio.run(main())
