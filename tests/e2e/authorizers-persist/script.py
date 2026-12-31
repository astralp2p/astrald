#!/usr/bin/env python3
"""Driver: set an action-wide and an actor-specific authorizer on node1.

The driver acts and judges nothing: it sets two assignments of one action with
`auth.set_authorizer`. The harness restarts node1 next (test.toml `restart`),
and the oracle looks for them.

why an endpoint no node serves: the assignments are stored and the restart
keeps them, so nothing has to answer a question. An authority is resolved when
it is first asked, never when it is set.

why the same endpoint for both: the oracle reads the endpoint back from each
assignment, so a restart that kept the action-wide one and lost the actor's
fails on the actor.
"""
import asyncio

import astral

from lib.sessionio import load, write_facts

# why this action: no module and no app defines it, so the assignments decide
# nothing node1 asks while they stand. auth.set_authorizer takes any name.
ACTION = "test.authorizers_persist_action"
# why these keys: 1 G and 2 G of secp256k1 are valid public keys that no node
# in any world holds.
AUTHORITY = "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"
ACTOR = "02c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee5"
ENDPOINT = f"astral://{AUTHORITY}:control.authorize"


async def main():
    n1 = load()["nodes"]["node1"]
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        # why: a failed driver never reaches the oracle, and an action-wide
        # assignment to an authority nobody runs would outlive the test.
        try:
            await c.auth.set_authorizer(ACTION, ENDPOINT)
            await c.auth.set_authorizer(ACTION, ENDPOINT, actor=ACTOR)
        except BaseException:
            await c.auth.remove_authorizer(ACTION, actor=ACTOR)
            await c.auth.remove_authorizer(ACTION)
            raise

    write_facts({"authorizers": {
        "action": ACTION, "endpoint": ENDPOINT, "actor": ACTOR,
        "restarts_before": n1.get("restarts") or 0,
    }})
    print("driver: an action-wide and an actor-specific authorizer are set")


asyncio.run(main())
