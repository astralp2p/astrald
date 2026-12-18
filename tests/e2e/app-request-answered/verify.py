#!/usr/bin/env python3
"""Oracle: the app's request reached every member, only the manager's answer
counted, the app read it, and the op refused what it must.

The swarm is node1 (the manager: the User's key node), node2 (hosts the app)
and node3, members with no power. The driver left the answers as the nodes gave
them and the app's own follow; the oracle reads each node's own SwarmState and
`user.swarm_requests`, and judges:

- the roles: node1's membership carries the manager role, node2's and node3's
  do not;
- the request: every member lists the one request the app filed, `open`, filed by
  the app for node3 with the intent, signed, within an hour (a request no answer
  ends);
- the answers: node2 and node3 were refused with `no power`, approval and
  decline alike, and node1's approval was signed by node1; every member comes to
  hold node1's approval of the request and no other answer to it;
- the app: its follow lists its request and node1's approval, both, and the
  entries it lists are those the node holds;
- the refusals: a subject that is no one and two intents the request refuses
  answer `invalid app request`, the 64th request of the app is filed, the 65th
  answers `too many open app requests`, and the set holds exactly 64 requests of
  the app, none of the refused.
"""
import asyncio
import time
from datetime import datetime, timedelta

import astral

from lib import swarmstate
from lib.claim import MANAGER, MEMBER
from lib.sessionio import load

APP_REQUEST = "mod.apphost.signed_app_request"
APPROVAL = "mod.user.signed_approval"
DECLINE = "mod.user.signed_decline"
CONTRACT = "mod.auth.signed_contract"
CAP = 64
DEADLINE = 30
# why 30 s: the scenarios' own bound for the swarm state sync (lib/swarm.py)
SYNC = 30.0
POLL = 0.5
HOUR = timedelta(hours=1)


def when(text: str) -> datetime:
    return datetime.fromisoformat(text)


async def app_requests(c, app: str) -> dict:
    """entry ID -> (status, the `AppRequest` of the signed entry) of each app
    request the app filed, as the node `c` is connected to lists them."""
    return {id_: (status, req["Object"]["AppRequest"], req["Object"])
            for id_, status, req in await swarmstate.requests(c, timeout=DEADLINE)
            if req["Type"] == APP_REQUEST
            and req["Object"]["AppRequest"]["FiledBy"] == app}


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


async def roles(c, members: list) -> dict:
    """identity -> the clause types of the Membership that gives it the member
    role, from the SwarmState of the node `c` is connected to."""
    out = {}
    for doc in (await swarmstate.entries(c, timeout=DEADLINE)).values():
        if doc["Type"] != CONTRACT:
            continue
        k = doc["Object"]["Contract"]
        types = {p["Type"] for p in k["Clauses"]}
        if MEMBER in types and k["Subject"] in members:
            out[k["Subject"]] = types
    return out


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    f = doc["facts"]["app_request"]
    app, request = f["app"], f["request"]
    nodes = {"node1": n1, "node2": n2, "node3": n3}
    ids = [n["identity"] for n in nodes.values()]

    async def on(name: str):
        return await astral.connect(nodes[name]["endpoint"], token=nodes[name]["token"])

    # the app's token authenticates as the app, on the node that hosts it
    async with await astral.connect(n2["endpoint"], token=f["token"]) as a:
        who = str(await a.apphost.whoami())
    assert who == app, f"the app's token authenticates as {who}, not {app}"

    # the roles the answers rest on
    async with await on("node1") as c:
        held = await roles(c, ids)
    assert set(held) == set(ids), f"node1 holds memberships of {sorted(held)}; want {sorted(ids)}"
    managers = sorted(i for i, types in held.items() if MANAGER in types)
    assert managers == [n1["identity"]], (
        f"the manager role belongs to {managers}; want node1 {n1['identity']} alone")

    # the request reached every member, filed by the app, open and signed
    assert not f["missing"], f"{f['missing']} listed no request {request} {SYNC:.0f} s after it was filed"
    for name in nodes:
        async with await on(name) as c:
            filed = await app_requests(c, app)
        assert request in filed, f"{name} lists no request {request} of the app"
        status, body, entry = filed[request]
        assert status == "open", (
            f"{name} lists the request {status}; want open, since no answer ends it")
        assert body["Subject"] == n3["identity"] and body["Intent"] == "open the door", (
            f"{name} lists the request for {body['Subject']} to {body['Intent']!r}; "
            f"want node3 {n3['identity']} to 'open the door'")
        assert entry["FiledBySig"]["Data"], f"{name} lists the request unsigned"
        window = when(body["Timeout"]) - when(body["FiledAt"])
        assert timedelta(0) < window <= HOUR, f"{name} lists a window of {window}; want an hour at most"

    # the answers the nodes gave
    a = f["answers"]
    for key in ("node3_approve", "node3_decline", "node2_approve", "node2_decline"):
        assert not a[key]["ok"] and a[key]["error"] == "no power", (
            f"{key}: a member with no manager role was answered {a[key]}; want the refusal "
            "'no power'")
    approved = a["node1_approve"]
    assert approved["ok"], f"the manager's approval was refused: {approved}"
    approval = approved["value"]["Approval"]
    assert approval["Issuer"] == n1["identity"] and approval["RequestID"] == request, (
        f"node1's answer is {approval}; want its own approval of {request}")

    # node1's approval reaches every member, and it is the only answer
    deadline = time.monotonic() + SYNC
    while True:
        got = {}
        for name in nodes:
            async with await on(name) as c:
                got[name] = await answers_of(c, request)
        want = [(APPROVAL, n1["identity"])]
        if all(v == want for v in got.values()) or time.monotonic() > deadline:
            break
        await asyncio.sleep(POLL)
    for name, answered in got.items():
        assert answered == [(APPROVAL, n1["identity"])], (
            f"{name} holds the answers {answered} to the request; want node1's approval alone")

    # the app read the answer through its follow
    follow = {ref_id: kind for ref_id, kind in f["followed"]}
    assert follow.get(request) == APP_REQUEST, f"the app's follow lists {follow}; want its request {request}"
    approvals = [i for i, kind in follow.items() if kind == APPROVAL]
    assert len(approvals) == 1, f"the app's follow lists {len(approvals)} approvals; want node1's"
    async with await on("node2") as c:
        entries = await swarmstate.entries(c, timeout=DEADLINE)
    body = entries[approvals[0]]["Object"]["Approval"]
    assert body["Issuer"] == n1["identity"] and body["RequestID"] == request, (
        f"the approval the app follows is {body}; want node1's of {request}")

    # what the op refuses
    for key, why in (("zero_subject", "a subject that is no one"),
                     ("intent_past_limit", "an intent of 65 bytes"),
                     ("intent_not_ascii", "an intent of non-ASCII letters")):
        r = f["refused"][key]
        assert not r["ok"] and r["error"] == "invalid app request", (
            f"{why} was answered {r}; want 'invalid app request'")
    bad = [r for r in f["filled"] if not r["ok"]]
    assert len(f["filled"]) == CAP - 1 and not bad, (
        f"the app filed {len(f['filled'])} more requests, refused {bad}; want {CAP - 1} filed")
    r = f["over_cap"]
    assert not r["ok"] and r["error"] == "too many open app requests", (
        f"request {CAP + 1} was answered {r}; want 'too many open app requests'")

    # and filed nothing but the CAP requests
    async with await on("node2") as c:
        filed = await app_requests(c, app)
    intents = sorted(b["Intent"] for _, b, _ in filed.values())
    assert len(filed) == CAP, f"node2 lists {len(filed)} requests of the app; want {CAP}"
    assert "one too many" not in intents and not any(
        i == "a" * 65 or i == "otw\u00f3rz" for i in intents), (
        f"node2 lists a request the op refused: {intents}")
    assert not any(b["Subject"] == "00" * 33 for _, b, _ in filed.values()), (
        "node2 lists a request for a subject that is no one")
    print("oracle: the app's request reached node1, node2 and node3 open; node1, the manager, "
          "approved it, node2 and node3 were refused 'no power', the app followed the approval, "
          f"and the op refused the bad subject, the bad intents and request {CAP + 1}")


asyncio.run(main())
