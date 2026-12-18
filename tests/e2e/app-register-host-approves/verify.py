#!/usr/bin/env python3
"""Oracle: node2 approved its own registration, and node1, the Privileged
node, approved nothing.

node2 is a Member with register_auto_approve on, as the harness turns it on,
so it approves the registrations it files. node1 holds the swarm manager
role, which lets it approve any registration through user.answer_request,
and nobody calls it. The oracle reads:

- on node2, with the app's token: it authenticates as the app it was answered;
- on node2, `user.swarm_requests`: one registration request node2 filed under
  the name, `fulfilled`, with the SHA-256 of the driver's nonce;
- on node1 and on node2, once node1 holds the request and its result and
  SETTLE more: the request's answers and result in each SwarmState, an
  Approval signed by node2, none signed by node1, and one contract naming the
  request, the app's hosted identity contract node2 issued the app.
"""
import asyncio
import base64
import hashlib
import time

import astral

from lib import swarmstate
from lib.sessionio import load

REGISTRATION = "mod.apphost.signed_register_identity_request"
APPROVAL = "mod.user.signed_approval"
CONTRACT = "mod.auth.signed_contract"
DEADLINE = 30
# why: the swarm state sync brings node2's entries to node1; 30 s is the
# scenarios' own bound for it (lib/swarm.py SYNC_WAIT).
SYNC = 30.0
POLL = 0.5
# why: a node that approved others' registrations on its own did it as soon
# as its reactor read the request; 5 s is many passes of that reactor.
SETTLE = 5.0


async def filed(c, node: str, name: str) -> list:
    """(entry ID, status, request) of each registration request `node` filed
    under `name`, from user.swarm_requests."""
    out = []
    for id_, status, req in await swarmstate.requests(c, timeout=DEADLINE):
        if req["Type"] != REGISTRATION:
            continue
        body = req["Object"]["RegisterIdentityRequest"]
        if body["FiledBy"] == node and body["Name"] == name:
            out.append((id_, status, body))
    return out


async def naming(c, request: str) -> tuple:
    """Whether the set holds `request`, the issuers of the Approvals of it,
    and the (issuer, subject) of each contract whose RequestID is `request`,
    read from the SwarmState."""
    held, approvers, results = False, [], []
    for id_, entry in (await swarmstate.entries(c, timeout=DEADLINE)).items():
        if id_ == request:
            held = True
        elif entry["Type"] == APPROVAL:
            a = entry["Object"]["Approval"]
            if a["RequestID"] == request:
                approvers.append(a["Issuer"])
        elif entry["Type"] == CONTRACT:
            k = entry["Object"]["Contract"]
            if k.get("RequestID") == request:
                results.append((k["Issuer"], k["Subject"]))
    return held, approvers, results


async def synced(c, request: str) -> None:
    """Wait until the set behind `c` holds `request` and a contract naming it."""
    deadline = time.monotonic() + SYNC
    while True:
        held, _, results = await naming(c, request)
        if held and results:
            return
        assert time.monotonic() < deadline, (
            f"node1 holds request {request}: {held}, and contracts naming it: "
            f"{results}, after {SYNC} s; want both")
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    f = doc["facts"]["register_host_approves"]
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    app = f["identity"]

    async with await astral.connect(n2["endpoint"], token=f["token"]) as a:
        who = str(await a.apphost.whoami())
    assert who == app, f"the token authenticates as {who}, not {app}"

    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        requests = await filed(c, n2["identity"], f["name"])
    assert len(requests) == 1, (
        f"node2 filed {len(requests)} request(s) under {f['name']!r}; want 1")
    (request, status, body), = requests
    want = base64.b64encode(hashlib.sha256(f["nonce"].encode()).digest()).decode()
    assert body["RegistrantHash"] == want, (
        f"the request holds registrant hash {body['RegistrantHash']!r}; want "
        f"the SHA-256 of the driver's nonce {want!r}")
    assert status == "fulfilled", f"the request reads {status!r}; want fulfilled"

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        await synced(c, request)
    await asyncio.sleep(SETTLE)

    for name, node in (("node1", n1), ("node2", n2)):
        async with await astral.connect(node["endpoint"], token=node["token"]) as c:
            _, approvers, results = await naming(c, request)
        assert approvers == [n2["identity"]], (
            f"{name}'s set holds Approvals of the request by {approvers}; want "
            f"node2's {n2['identity']} alone and never node1's {n1['identity']}: "
            "only the host approves a registration on its own")
        assert results == [(n2["identity"], app)], (
            f"{name}'s set holds the contracts {results} naming the request; "
            f"want node2's hosted identity contract node2 {n2['identity']} -> "
            f"{app}")
    print("oracle: node2 approved its own registration and minted the app the "
          "token names; node1 held the request and approved nothing")


asyncio.run(main())
