#!/usr/bin/env python3
"""Driver: joins the swarm must refuse, and a join the User declines.

In the adopt-node swarm (node1 and node2, one User), with `ar-joiner`, a
fresh node:

1. snapshot both nodes' rosters and the id of each node's active contract;
2. `ar-joiner` calls `user.join` for a name nothing carries, for the zero
   identity (as the name `anyone` and as 66 zeros) and for itself, and node2,
   already a member, calls it through node1; each op answers before it asks
   any carrier;
3. `ar-joiner` joins through node1 and the User declines its request;
4. record each answer, and the decline, as the `answers` and `declined`
   facts.

The oracle judges the answers and reads the swarm itself; this driver never
decides whether the refusals are right or the roster held.

why a decline is no refusal of the join: a Decline is information, and the
request stays open until its hour passes (user.RequestTimeout), so the call
of the joiner keeps waiting. The driver lets it wait SETTLE_DECLINE seconds and
records whether it ended.
"""
import asyncio

import astral
from astral.objectid import object_id

from lib import joinreq, jsonops
from lib.sessionio import load, write_facts
from lib.swarm import link

# why: a refusal of the op precedes any carrier, so it answers within the
# node's own round trip; the bound only ends a call that went the wrong way.
DEADLINE = 30.0
# why: user.join answers the zero identity by name (`anyone`, resolved by the
# node) and by its 66 hex zeros, and an unknown name by the directory lookup,
# so each is its own case.
UNKNOWN = "adopt-refusals-nobody"
ZERO_HEX = "0" * 66
# why: the carrier files the request and the joiner signs the proposal within
# a second; the User's decline then needs the request, not the signature. The
# rest is the time the join has to end if a decline could end it.
SETTLE_DECLINE = 10.0
# why: the swarm's tasks run asynchronously after a join that went through; a
# refused join issues no membership, but a regression that lets one through
# would only show once its sync has landed.
SETTLE = 3.0


async def join_outcome(joiner: dict, name: str) -> dict:
    """`user.join` for `name` as the node `joiner` itself: how the op answers."""
    qs = f"user.join?node={name}&out=json"
    try:
        async with await astral.connect(joiner["endpoint"], token=joiner["token"]) as c:
            await asyncio.wait_for(jsonops.value(c, qs), DEADLINE)
    except jsonops.OpError as e:
        return {"outcome": "refused", "message": str(e)}
    except Exception as e:  # noqa: BLE001 — recorded, the oracle rejects it
        return {"outcome": "failed", "message": f"{type(e).__name__}: {e}"}
    return {"outcome": "answered", "message": "a membership"}


async def decline(joiner: dict, carrier: dict, user_token: str) -> dict:
    """`joiner` joins through `carrier` and the User declines its request: the
    Decline the carrier wrote, and whether the join ended."""
    join = asyncio.ensure_future(joinreq.join_until(joiner, carrier, SETTLE_DECLINE))
    try:
        answer = await joinreq.answer_join(carrier, user_token, joiner["identity"],
                                           answer="decline", window=DEADLINE)
        joined = await join
    except Exception as e:  # noqa: BLE001 — recorded, the oracle rejects it
        return {"error": f"{type(e).__name__}: {e}"}
    finally:
        join.cancel()
        await asyncio.gather(join, return_exceptions=True)
    return {"decline": answer, "joined": joined is not None}


async def main():
    doc = load()
    n1, n2, fresh = (doc["nodes"][n] for n in ("node1", "node2", "ar-joiner"))
    user_token = doc["facts"]["user_token"]

    # what the swarm looks like to each of its two nodes, and the contract each
    # holds (read by its peer: user.contract answers a directly linked node)
    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        r1 = sorted(str(m.identity) for m in await c.user.swarm_status())
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        r2 = sorted(str(m.identity) for m in await c.user.swarm_status())
        k1 = str(object_id(await c.user.contract(target=n1["identity"])))
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        k2 = str(object_id(await c.user.contract(target=n2["identity"])))

    answers = {}
    answers["unknown"] = await join_outcome(fresh, UNKNOWN)
    answers["zero_name"] = await join_outcome(fresh, "anyone")
    answers["zero_hex"] = await join_outcome(fresh, ZERO_HEX)
    answers["self"] = await join_outcome(fresh, fresh["identity"])
    answers["member"] = await join_outcome(n2, n1["identity"])

    await link(fresh, n1)
    declined = await decline(fresh, n1, user_token)
    await asyncio.sleep(SETTLE)

    write_facts({"roster_before": {"node1": r1, "node2": r2},
                 "contracts_before": {"node1": k1, "node2": k2},
                 "answers": answers, "declined": declined})
    for k, v in answers.items():
        print(f"driver: join {k}: {v['outcome']}: {v['message']}")
    print(f"driver: decline: {declined}")


asyncio.run(main())
