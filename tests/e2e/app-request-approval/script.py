#!/usr/bin/env python3
"""Driver: an app on ar2 raises four requests and hears their outcomes.

The driver appoints a manager on the fresh node ar1 (sys.register_manager,
with ar1's token), and the manager claims ar1 from new words
(user.bootstrap), so ar1 holds the User's key and ManageSwarmAction. ar2 joins
through ar1 as a plain member, the host of the app.

The app is a long-lived process (lib/apps.py, `driver serve`) that outlives
this driver: the harness restarts ar2 after it (test.toml `restart`), and the
oracle finds the same process again. It registers on ar2, whose registration
ar1 approves on its own, serves apphost.request_answered and files four
requests in order (driver/main.go). The driver answers each once the app's
state names it:

1. level user, the app waits on its stream: the manager approves it as=user
   on ar1;
2. level manage_swarm, the app left the stream: ar1's node token approves it
   as=node;
3. level manage_swarm, open for 30 s, the app left: ar2's node token
   approves it as=node, which ar2 refuses (no ManageSwarm), and the request
   expires;
4. level user, the app left: the manager declines it as=user on ar1. The
   app's handler acks no delivery of it until ar2 registers the handler
   again, after the restart.

The driver waits until request 1 ended on the stream, requests 2 and 3 were
delivered by callback and request 4 had a refused delivery, and records each
answer or refusal, the requests and the app (`app_request_approval`).

why jsonops: astral-py binds none of sys.register_manager, user.bootstrap or
user.answer_request, and the ops' JSON form is the node's own.
"""
import asyncio
import time

import astral
from astral.errors import AstralError

from lib import apps, joinreq, jsonops
from lib.sessionio import load, write_facts
from lib.swarm import admit, link

PKG = "tests/e2e/app-request-approval/driver"
NAME = "app-request-approval-app"
MANAGER = {"Type": "mod.sys.register_manager_request", "Object": {"Name": "manager"}}
# why a minute: a registration and each answer wait for a sync of ar2's set
# to ar1; a minute is the join scenarios' own deadline (lib/swarm.py).
WINDOW = 60.0
# why longer: request 3 expires 30 s after it was filed
EXPIRY_WAIT = 90.0
POLL = 0.5


async def answer(node: dict, token: str, request: str, verb: str, as_: str,
                 retry: bool = True) -> dict:
    """Answer `request` on `node` with `token`: the object the node answered,
    or the refusal's text. With `retry`, try again while the node refuses,
    until it has pulled the request and the app's hosted_app contract."""
    deadline = time.monotonic() + WINDOW
    async with await astral.connect(node["endpoint"], token=token) as c:
        while True:
            try:
                return {"refused": False,
                        "answer": await jsonops.value(c, joinreq.answer_query(request, verb, as_))}
            except (AstralError, jsonops.OpError) as e:
                if not retry or time.monotonic() >= deadline:
                    return {"refused": True, "detail": str(e)}
            await asyncio.sleep(POLL)


def request_of(app, step: str, ready, timeout: float = WINDOW) -> dict:
    """The app's record of request `step` once `ready` holds for it."""
    s = app.wait_state(lambda s: ready(s.get("requests", {}).get(step) or {}), timeout=timeout)
    return s["requests"][step]


def deliveries(s: dict, step: str) -> list:
    return [d for d in s.get("deliveries", []) if d["step"] == step]


async def main():
    doc = load()
    ar1, ar2 = doc["nodes"]["ar1"], doc["nodes"]["ar2"]

    # why ar1's token: the E2E tokenless list omits sys.register_manager.
    async with await astral.connect(ar1["endpoint"], token=ar1["token"]) as c:
        manager = await jsonops.value(c, "sys.register_manager?in=json&out=json", MANAGER)
    token = manager["Token"]
    async with await astral.connect(ar1["endpoint"], token=token) as m:
        claim = await jsonops.value(m, "user.bootstrap?generate=true&out=json")
    await link(ar1, ar2)
    await admit(ar1, ar2, token, as_="user")

    binary = apps.build_go(PKG)
    app = apps.spawn(NAME, [str(binary), "serve"], env={
        "APP_NODE_ENDPOINT": ar2["endpoint"], "APP_NODE_TOKEN": ar2["token"],
        "APP_HOST_IP": ar2["host_ip"]})
    app.wait_state(lambda s: s.get("attaches", 0) >= 1, timeout=2 * WINDOW)

    facts = {"user": claim["Identity"], "ar2_restarts_before": ar2.get("restarts") or 0}
    r1 = request_of(app, "1", lambda r: r.get("id"))
    facts["approve_1"] = await answer(ar1, token, r1["id"], "approve", "user")
    r2 = request_of(app, "2", lambda r: r.get("left"))
    facts["approve_2"] = await answer(ar1, ar1["token"], r2["id"], "approve", "node")
    r3 = request_of(app, "3", lambda r: r.get("left"))
    facts["approve_3"] = await answer(ar2, ar2["token"], r3["id"], "approve", "node", retry=False)
    r4 = request_of(app, "4", lambda r: r.get("left"))
    facts["decline_4"] = await answer(ar1, token, r4["id"], "decline", "user")

    s = app.wait_state(lambda s: s.get("requests", {}).get("1", {}).get("outcome")
                       and any(d["acked"] for d in deliveries(s, "2"))
                       and any(d["acked"] for d in deliveries(s, "3"))
                       and any(not d["acked"] for d in deliveries(s, "4")),
                       timeout=EXPIRY_WAIT)
    facts.update({"app": s["identity"], "pid": app.pid, "ar2": ar2["identity"],
                  "attaches_before": s["attaches"],
                  "requests": {k: v["id"] for k, v in s["requests"].items()}})
    write_facts({"app_request_approval": facts})
    print(f"driver: app {s['identity'][:12]}… on ar2 filed four requests; request 1 "
          f"ended {s['requests']['1']['outcome']} on its stream, 2 and 3 were "
          f"delivered by callback, and 4 waits for ar2's restart")


asyncio.run(main())
