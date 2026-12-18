#!/usr/bin/env python3
"""Driver: an app on node2 raises an app request, the swarm answers it, and
the op refuses what it must, in a swarm of node1 (the manager), node2 and node3.

The driver acts and judges nothing. It registers an app on node2, which approves
its own apps, and the app, with its own token, files `apphost.raise_app_request`
for node3 as the subject. Once all three members hold the request, node3 and node2,
members without the manager role, answer it with `user.answer_request` and node1,
which holds the manager role from `user.bootstrap`, answers it too. The app
follows the swarm state (`user.follow_swarm_state`) until the approval shows in
what it sees. The app then files requests the op must refuse (a subject that is
no one, an intent of no printable ASCII) and files up to the cap of one app, one
more than it may. Each outcome goes into the `app_request` fact as the node
answered it.

why the member answers first: the manager's approval is the entry that counts,
and a refused answer must find the request in the member's own set, or the
refusal would be "no such request" and not the role's.
why a raw query: astral-py binds neither `apphost.raise_app_request`,
`user.answer_request` nor `user.follow_swarm_state`.
"""
import asyncio
import time
from urllib.parse import urlencode

import astral

from lib import jsonops, swarmstate
from lib.registration import register
from lib.sessionio import load, write_facts
from lib.swarm import await_host

NAME = "app-request-answered"
APP_REQUEST = "mod.apphost.signed_app_request"
APPROVAL = "mod.user.signed_approval"
# why: the cap of one app in mod/apphost/src/op_raise_app_request.go
# (maxOpenAppRequestsPerApp); the oracle holds the filled count to it
CAP = 64
DEADLINE = 60
# why 30 s: the scenarios' own bound for the swarm state sync (lib/swarm.py)
SYNC = 30.0
POLL = 0.5


async def attempt(coro) -> dict:
    """What an op answered: `{"ok": True, "value": ...}` or the text of its
    error_message as `{"ok": False, "error": ...}`."""
    try:
        return {"ok": True, "value": await coro}
    except jsonops.OpError as e:
        return {"ok": False, "error": str(e)}


def raise_qs(subject: str, intent: str) -> str:
    return "apphost.raise_app_request?" + urlencode(
        {"subject": subject, "intent": intent, "out": "json"})


async def holds(node: dict, request: str) -> bool:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return any(id_ == request for id_, _, _ in
                   await swarmstate.requests(c, timeout=DEADLINE))


async def wait_held(nodes: list, request: str) -> list:
    """Wait until every node of `nodes` lists the request, or the sync bound
    passes; the identities of those that still list none, for the oracle to
    judge."""
    deadline = time.monotonic() + SYNC
    while True:
        missing = [n["identity"] for n in nodes if not await holds(n, request)]
        if not missing or time.monotonic() > deadline:
            return missing
        await asyncio.sleep(POLL)


async def answer(node: dict, request: str, verdict: str) -> dict:
    """`user.answer_request` on `node` as the node itself, signed by its key."""
    qs = "user.answer_request?" + urlencode(
        {"id": request, "answer": verdict, "as": "node", "out": "json"})
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return await attempt(jsonops.value(c, qs, timeout=DEADLINE))


async def followed(app) -> list:
    """What the app's follow of the swarm state lists: `(ID, Kind)` of each ref
    up to the snapshot's end."""
    docs = await jsonops.stream(app, "user.follow_swarm_state?out=json",
                                timeout=DEADLINE)
    return [(d["Object"]["ID"], d["Object"]["Kind"]) for d in docs]


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    nonce = f"{NAME}-nonce"

    async with await astral.connect(n2["endpoint"]) as c:     # no token
        token = await register(c, NAME, nonce, timeout=DEADLINE)
    app = token["Identity"]
    # why: node1 and node3 admit the app's request only once they hold its hosting
    # contract, which reaches them by the sync alone
    for peer in (n1, n3):
        await await_host(peer, app, n2["identity"])

    facts = {"app": app, "token": token["Token"], "subject": n3["identity"]}
    async with await astral.connect(n2["endpoint"], token=token["Token"]) as a:
        raised = await attempt(jsonops.value(
            a, raise_qs(n3["identity"], "open the door"), timeout=DEADLINE))
        assert raised["ok"], f"the app's first request was refused: {raised}"
        request = facts["request"] = raised["value"]
        facts["missing"] = await wait_held([n1, n2, n3], request)

        facts["answers"] = {
            "node3_approve": await answer(n3, request, "approve"),
            "node3_decline": await answer(n3, request, "decline"),
            "node2_approve": await answer(n2, request, "approve"),
            "node2_decline": await answer(n2, request, "decline"),
            "node1_approve": await answer(n1, request, "approve"),
        }

        # the approval reaches node2, where the app follows, by the sync
        deadline = time.monotonic() + SYNC
        while True:
            refs = await followed(a)
            if any(kind == APPROVAL for _, kind in refs) or time.monotonic() > deadline:
                break
            await asyncio.sleep(POLL)
        facts["followed"] = refs

        zero = "anyone"
        facts["refused"] = {
            "zero_subject": await attempt(jsonops.value(
                a, raise_qs(zero, "open the door"), timeout=DEADLINE)),
            "intent_past_limit": await attempt(jsonops.value(
                a, raise_qs(n3["identity"], "a" * 65), timeout=DEADLINE)),
            "intent_not_ascii": await attempt(jsonops.value(
                a, raise_qs(n3["identity"], "otwórz"), timeout=DEADLINE)),
        }

        filled = []
        for i in range(CAP - 1):      # the first request is one of the CAP
            filled.append(await attempt(jsonops.value(
                a, raise_qs(n3["identity"], f"fill {i}"), timeout=DEADLINE)))
        facts["filled"] = filled
        facts["over_cap"] = await attempt(jsonops.value(
            a, raise_qs(n3["identity"], "one too many"), timeout=DEADLINE))

    write_facts({"app_request": facts})
    print(f"driver: the app {app} raised {request}, node1 answered it, "
          f"and the op refused the app's request {CAP + 1}")


asyncio.run(main())
