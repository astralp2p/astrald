#!/usr/bin/env python3
"""Driver: nodes join and are adopted with powers, and a word that is no power is refused.

In the adopt-node swarm (node1 holds the User's key, node2 is a Member), with
five fresh nodes:

1. `jp-trusted` joins through node1 asking for `manage_user_data`; node1's node
   key issues the membership and answers it as the node (lib/swarm.py `admit`).
2. `jp-manager` joins through node1 asking for `manage_swarm`; the User issues
   it and answers it.
3. `jp-leaf` joins through `jp-manager`, which is no key node, asking for no
   power; `jp-manager` issues the membership and answers it with its own node
   token.
4. The node token of `jp-manager` calls `user.adopt` for `jp-adopted` with
   `manage_user_data`; `jp-manager` issues that membership too.
5. `jp-spare` calls `user.join` through node1 with `trusted`, with `manager`,
   and with a list that holds one such word, and the User calls `user.adopt`
   for it with `trusted`; each answers at once. `jp-spare` never joins.

The driver records each membership as the join or adopt answered it, and each
refusal as the node worded it. It judges nothing: the oracle reads the
swarm itself.

why the power words are manage_user_data and manage_swarm: astral-go
`user.PowerRole` names those two. `trusted` and `manager` are the roles they
grant, not words a join may carry, so they are the unknown powers.
"""
import asyncio

import astral

from lib import jsonops
from lib.sessionio import load, write_facts
from lib.swarm import adopt, admit, link

TRUSTED = "manage_user_data"
MANAGER = "manage_swarm"
# why: a refused power answers before any carrier is asked, so a join that is
# not refused at once has gone the wrong way.
DEADLINE = 15.0
# why: a join waits for the issuer's answer and the joiner's signature, which
# take a second or two; a join that waits longer has gone the wrong way.
ANSWER = 30.0


async def refusal(coro) -> dict:
    """One call that must be refused: how it ended."""
    try:
        await asyncio.wait_for(coro, DEADLINE)
    except (asyncio.TimeoutError, TimeoutError):
        return {"outcome": "waiting", "message": f"no answer within {DEADLINE:.0f} s"}
    except Exception as e:  # noqa: BLE001 — recorded, the oracle rejects it
        # RemoteError's message is the node's own error_message
        return {"outcome": "refused", "message": getattr(e, "message", None) or str(e)}
    return {"outcome": "answered", "message": ""}


async def member(coro) -> dict:
    """A join or an adoption that must answer a membership: the membership, or
    how it ended.

    why a value and not a raise: the oracle judges, and a join that never
    answers is its verdict to give.
    """
    try:
        return await coro
    except Exception as e:  # noqa: BLE001 — recorded, the oracle rejects it
        return {"error": f"{type(e).__name__}: {e}"[:300]}


async def join_with(joiner: dict, carrier: dict, powers: str) -> dict:
    qs = f"user.join?node={carrier['identity']}&powers={powers}&out=json"
    async with await astral.connect(joiner["endpoint"], token=joiner["token"]) as c:
        try:
            await asyncio.wait_for(jsonops.value(c, qs), DEADLINE)
        except jsonops.OpError as e:
            return {"outcome": "refused", "message": str(e)}
        except asyncio.TimeoutError:
            return {"outcome": "waiting", "message": f"no answer within {DEADLINE:.0f} s"}
    return {"outcome": "answered", "message": ""}


async def main():
    doc = load()
    nodes, user_token = doc["nodes"], doc["facts"]["user_token"]
    n1, trusted, manager, leaf, adopted, spare = (
        nodes[n] for n in ("node1", "jp-trusted", "jp-manager", "jp-leaf", "jp-adopted", "jp-spare"))

    for peer in (trusted, manager, spare):
        await link(n1, peer)
    await link(manager, leaf)
    await link(manager, adopted)

    answers = {
        "trusted": await member(admit(n1, trusted, user_token, powers=TRUSTED, timeout=ANSWER)),
        "manager": await member(admit(n1, manager, user_token, powers=MANAGER, timeout=ANSWER)),
        # why the node token of the carrier: it issues these two itself, and
        # the User's token is node1's, which is no token of jp-manager
        "leaf": await member(admit(manager, leaf, manager["token"], timeout=ANSWER)),
        "adopted": await member(adopt(manager, manager["token"], adopted, powers=TRUSTED, timeout=ANSWER)),
    }

    refusals = {
        "join trusted": await join_with(spare, n1, "trusted"),
        "join manager": await join_with(spare, n1, "manager"),
        "join list": await join_with(spare, n1, f"{MANAGER},owner"),
        "adopt trusted": await refusal(adopt(n1, user_token, spare, powers="trusted", timeout=DEADLINE)),
    }

    write_facts({"join_powers": {"answers": answers, "refusals": refusals}})
    for name, r in refusals.items():
        print(f"driver: {name}: {r['outcome']}: {r['message']}")
    for name, m in answers.items():
        if "error" in m:
            print(f"driver: {name}: {m['error']}")
            continue
        roles = [c["Type"] for c in m["Contract"]["Clauses"]]
        print(f"driver: {name}: issuer {m['Contract']['Issuer']}: {roles}")


asyncio.run(main())
