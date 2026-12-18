#!/usr/bin/env python3
"""Oracle: a request nobody answered in its window reads expired, and an answer
to it is refused, while an answer to an open request of the same app is not.

The driver planted two app requests of one throwaway app into node2, one filed
90 minutes ago (its hour is out) and one filed now, and the runner restarted
node2, so its set admitted them. Neither was answered. The oracle reads, on
node2 and on node1, which pulls them from node2:

- `user.swarm_requests`: the late request reads `expired` and the fresh one
  `open`;
- node1's `user.answer_request`, which holds the manager role, as itself and as
  the User, approving and declining the late request: each is refused with
  `request expired`, and no node comes to hold an answer to it;
- as the control, node1's approval of the fresh request: admitted, signed by
  node1, and the request still reads `open`, since an answer ends no app request.

why node1 answers: it holds the manager role (`user.bootstrap`) and the User's
key, so the only refusal left to an answer of the late request is its window.
"""
import asyncio
import time
from datetime import datetime, timedelta, timezone
from urllib.parse import urlencode

import astral

from lib import jsonops, swarmstate
from lib.sessionio import load

APP_REQUEST = "mod.apphost.signed_app_request"
APPROVAL = "mod.user.signed_approval"
DECLINE = "mod.user.signed_decline"
DEADLINE = 30
# why a minute: node1 pulls the entries from node2 once node2 is up and linked
SYNC = 60.0
POLL = 0.5


async def statuses(c, app: str) -> dict:
    """entry ID -> (status, the `AppRequest` of the signed entry) of each app
    request of the app that the node `c` is connected to lists."""
    return {id_: (status, req["Object"]["AppRequest"])
            for id_, status, req in await swarmstate.requests(c, timeout=DEADLINE)
            if req["Type"] == APP_REQUEST and req["Object"]["AppRequest"]["FiledBy"] == app}


async def wait_listed(c, name: str, f: dict) -> dict:
    """The requests of the app on the node `c` is connected to, once it lists the
    late and the fresh one."""
    deadline = time.monotonic() + SYNC
    while True:
        got = await statuses(c, f["app"])
        if {f["late"], f["fresh"]} <= set(got):
            return got
        assert time.monotonic() < deadline, (
            f"{name} lists {sorted(got)} of the app after {SYNC:.0f} s; want {f['late']} "
            f"and {f['fresh']}")
        await asyncio.sleep(POLL)


async def answered(c, id_: str, verdict: str, as_: str) -> dict:
    """`user.answer_request` on the node `c` is connected to: the answer, or
    the text of the error it refused with."""
    qs = "user.answer_request?" + urlencode(
        {"id": id_, "answer": verdict, "as": as_, "out": "json"})
    try:
        return {"ok": True, "value": await jsonops.value(c, qs, timeout=DEADLINE)}
    except jsonops.OpError as e:
        return {"ok": False, "error": str(e)}


async def answers_of(c, request: str) -> list:
    """`(type, issuer)` of each Approval and Decline of the request that the
    node `c` is connected to holds."""
    out = []
    for doc in (await swarmstate.entries(c, timeout=DEADLINE)).values():
        if doc["Type"] in (APPROVAL, DECLINE):
            body = doc["Object"]["Approval" if doc["Type"] == APPROVAL else "Decline"]
            if body["RequestID"] == request:
                out.append((doc["Type"], body["Issuer"]))
    return out


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    user_token = doc["facts"]["user_token"]
    f = doc["facts"]["app_request_expiry"]
    late, fresh = f["late"], f["fresh"]

    # the window: the late request was filed, and its hour was out, before the oracle ran
    for name, node in (("node2", n2), ("node1", n1)):
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            got = await wait_listed(c, name, f)
        (status, body), (fresh_status, fresh_body) = got[late], got[fresh]
        now = datetime.now(timezone.utc)
        assert datetime.fromisoformat(body["Timeout"]) < now - timedelta(minutes=5), (
            f"{name}: the late request times out at {body['Timeout']}; want it long past")
        assert datetime.fromisoformat(fresh_body["Timeout"]) > now + timedelta(minutes=30), (
            f"{name}: the fresh request times out at {fresh_body['Timeout']}; want it more than "
            "half an hour off")
        assert status == "expired", f"{name} lists the unanswered late request {status}; want expired"
        assert fresh_status == "open", f"{name} lists the fresh request {fresh_status}; want open"

    # the answers to the late request are refused, as the node and as the User
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        as_node = {v: await answered(c, late, v, "node") for v in ("approve", "decline")}
    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        as_user = {v: await answered(c, late, v, "user") for v in ("approve", "decline")}
    for who, results in (("node1", as_node), ("the User on node1", as_user)):
        for verdict, r in results.items():
            assert not r["ok"] and r["error"] == "request expired", (
                f"{who}'s {verdict} of the expired request was answered {r}; want the refusal "
                "'request expired'")

    # the control: the same node approves the open request
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        control = await answered(c, fresh, "approve", "node")
    assert control["ok"], f"node1's approval of the open request was refused: {control}"
    approval = control["value"]["Approval"]
    assert approval["Issuer"] == n1["identity"] and approval["RequestID"] == fresh, (
        f"node1's answer is {approval}; want its own approval of {fresh}")

    # no node holds an answer to the late request, and the statuses stand
    await asyncio.sleep(2)
    for name, node in (("node1", n1), ("node2", n2)):
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            held = await answers_of(c, late)
            got = await statuses(c, f["app"])
        assert held == [], f"{name} holds the answers {held} to the expired request; want none"
        assert got[late][0] == "expired", f"{name} lists the late request {got[late][0]}; want expired"
        assert got[fresh][0] == "open", (
            f"{name} lists the answered fresh request {got[fresh][0]}; want open, an answer ends no app request")
    print("oracle: the unanswered request of an hour ago reads expired on node1 and node2 and node1's "
          "answers to it, as the node and as the User, are refused 'request expired'; the open "
          "request of the same app is approved")


asyncio.run(main())
