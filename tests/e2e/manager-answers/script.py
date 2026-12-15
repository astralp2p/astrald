#!/usr/bin/env python3
"""Driver: the appointed manager of ma1 answers requests on ma1.

The driver appoints a manager on the fresh node ma1 (sys.register_manager,
with ma1's token), and the manager claims ma1 from new words
(user.bootstrap), so ma1 holds the User's key and ManageSwarmAction. Then:

1. ma2 calls user.join through ma1, and the manager finds the request with
   user.swarm_requests and approves it as=user;
2. an app registers on ma2 and asks it for SeeObjects
   (apphost.request_contract), and the manager approves the request with no
   as;
3. ma3 calls user.join through ma1, and the manager approves it as=node;
4. the manager declines ma3's request as=user;
5. ma2, with its own token, sends user.answer_request for ma3's request to
   ma1 over the link, and an app registered on ma1, not the manager, tries
   to approve it.

The driver acts and judges nothing: it records each answer or refusal, the
User and the two request IDs (`manager_answers`).

why jsonops: astral-py binds none of sys.register_manager, user.bootstrap,
user.swarm_requests, user.answer_request or apphost.request_contract, and the
ops' JSON form is the node's own.
"""
import asyncio
import time

import astral
from astral.errors import AstralError

from lib import joinreq, jsonops, permits
from lib.registration import register
from lib.sessionio import load, write_facts
from lib.swarm import link

MANAGER = {"Type": "mod.sys.register_manager_request", "Object": {"Name": "manager"}}
# why a minute: a join and a contract request each wait for a sync and an
# answer; a minute is the join scenarios' own deadline (lib/swarm.py).
WINDOW = 60.0
# why longer than the steps: ma3's join waits for the User, and the steps that
# answer it run while it waits. The client leaves at the end.
HOLD = 4 * WINDOW
POLL = 0.5


async def attempt(coro) -> dict:
    """Run one answer; report the object it answered or the refusal's text."""
    try:
        return {"refused": False, "answer": await coro}
    except (AstralError, jsonops.OpError) as e:
        return {"refused": True, "detail": str(e)}


async def join_answered(joiner: dict, carrier: dict, token: str) -> tuple:
    """`joiner` joins through `carrier` while the holder of `token` answers
    on `carrier` as=user; the membership and the answer."""
    join = asyncio.ensure_future(joinreq.join_until(joiner, carrier, WINDOW))
    reply = asyncio.ensure_future(joinreq.answer_join(carrier, token, joiner["identity"],
                                                      window=WINDOW, as_="user"))
    try:
        joined, answer = await asyncio.gather(join, reply)
    finally:
        join.cancel()
        reply.cancel()
        await asyncio.gather(join, reply, return_exceptions=True)
    if joined is None:
        raise TimeoutError(f"{joiner['identity']} did not join within {WINDOW:.0f} s")
    return joined, answer


async def open_join(c, joiner: str) -> str:
    """The entry ID of the open join request of `joiner` that the node `c`
    is connected to lists, once it lists one."""
    deadline = time.monotonic() + WINDOW
    while True:
        for id_, status in await joinreq.join_requests(c, joiner):
            if status == joinreq.OPEN:
                return id_
        assert time.monotonic() < deadline, (
            f"no open join request of {joiner} within {WINDOW:.0f} s")
        await asyncio.sleep(POLL)


async def new_app(node: dict, name: str) -> dict:
    """An app registered anonymously on `node`: its `Identity` and `Token`."""
    async with await astral.connect(node["endpoint"]) as c:
        return await register(c, name, timeout=WINDOW)


async def main():
    doc = load()
    ma1, ma2, ma3 = (doc["nodes"][n] for n in ("ma1", "ma2", "ma3"))

    # why ma1's token: the E2E tokenless list omits sys.register_manager.
    async with await astral.connect(ma1["endpoint"], token=ma1["token"]) as c:
        manager = await jsonops.value(c, "sys.register_manager?in=json&out=json", MANAGER)
    token = manager["Token"]
    async with await astral.connect(ma1["endpoint"], token=token) as m:
        claim = await jsonops.value(m, "user.bootstrap?generate=true&out=json")
    facts = {"manager": manager["Identity"], "user": claim["Identity"]}

    # 1. the manager approves ma2's join as=user
    await link(ma1, ma2)
    membership, answer = await join_answered(ma2, ma1, token)
    facts["join"] = {"membership": membership, "answer": answer}

    # 2. the manager approves an app's contract request with no as
    app = await new_app(ma2, "manager-answers-app")
    contract = await permits.grant(ma2["endpoint"], app["Token"], app["Identity"], token,
                                   [permits.SEE_OBJECTS], key_endpoint=ma1["endpoint"])
    facts["contract_request"] = {"app": app["Identity"],
                                 "request_id": contract["Contract"]["RequestID"]}

    # 3. to 5. ma3's join, which stays open
    await link(ma1, ma3)
    joining = asyncio.ensure_future(joinreq.join_until(ma3, ma1, HOLD))
    try:
        async with await astral.connect(ma1["endpoint"], token=token) as m:
            request = await open_join(m, ma3["identity"])
            facts["second_join"] = request
            facts["as_node"] = await attempt(jsonops.value(
                m, joinreq.answer_query(request, "approve", "node")))
            facts["decline"] = await attempt(jsonops.value(
                m, joinreq.answer_query(request, "decline", "user")))
        async with await astral.connect(ma2["endpoint"], token=ma2["token"]) as c:
            facts["over_link"] = await attempt(jsonops.value(
                c, joinreq.answer_query(request, "approve"), target=ma1["identity"]))
        other = await new_app(ma1, "manager-answers-other")
        async with await astral.connect(ma1["endpoint"], token=other["Token"]) as c:
            facts["other_app"] = await attempt(jsonops.value(
                c, joinreq.answer_query(request, "approve")))
    finally:
        joining.cancel()
        await asyncio.gather(joining, return_exceptions=True)

    write_facts({"manager_answers": facts})
    print(f"driver: the manager approved ma2's join as the User and the app's request as ma1, "
          f"and answered ma3's join: as=node {'refused' if facts['as_node']['refused'] else 'answered'}, "
          f"a decline as the User {'refused' if facts['decline']['refused'] else 'answered'}")


asyncio.run(main())
