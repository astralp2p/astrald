#!/usr/bin/env python3
"""Driver: a token-less registration on two unclaimed nodes, one with
register_self_approve on and one with the default.

The driver acts and judges nothing. It registers an app without a token on
`selfapprove-on` and on `selfapprove-off`, and records each answer, the token
or the node's refusal, in the `register_unclaimed` fact; the oracle judges.

why both: a refusal beside a registration that fails for everyone proves
nothing, and a token beside a refusal of the same call shows the switch
decided.
"""
import asyncio

import astral
from astral.errors import AstralError, RemoteError

from lib.registration import register
from lib.sessionio import load, write_facts

NAME = "app-register-unclaimed"
# why a deadline: an unclaimed node answers at once, and a client's default
# is 60 s
DEADLINE = 30


async def attempt(node: dict) -> dict:
    """A token-less registration on node: its token, or how it was refused."""
    async with await astral.connect(node["endpoint"]) as c:     # no token
        try:
            token = await register(c, NAME, timeout=DEADLINE)
        except AstralError as e:
            text = e.message if isinstance(e, RemoteError) else str(e)
            return {"refused": True, "error": type(e).__name__, "text": text}
    return {"refused": False, "identity": token["Identity"], "token": token["Token"]}


async def main():
    nodes = load()["nodes"]
    facts = {name: await attempt(nodes[name])
             for name in ("selfapprove-on", "selfapprove-off")}
    write_facts({"register_unclaimed": facts})
    for name, r in facts.items():
        print(f"driver: {name}: {r.get('text') or r['identity']}")


asyncio.run(main())
