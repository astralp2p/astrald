#!/usr/bin/env python3
"""Oracle: node1, the Privileged node, approved node2's registration, and
node2 approved nothing.

node2 is a Member with register_self_approve off, so no clause gives it power
over its own registration. The oracle reads node2 itself, with node2's token:

- the token authenticates as the app it was answered;
- `user.swarm_requests` lists one registration request node2 filed under the
  name, `fulfilled`, with the SHA-256 of the driver's nonce;
- SwarmState holds the request's answers and result: an Approval signed by
  node1, none signed by node2, and one contract naming the request, the app's
  hosted identity contract node2 issued the app.
"""
import asyncio
import base64
import hashlib

import astral

from lib import swarmstate
from lib.sessionio import load

REGISTRATION = "mod.apphost.signed_register_identity_request"
APPROVAL = "mod.user.signed_approval"
CONTRACT = "mod.auth.signed_contract"
DEADLINE = 30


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
    """The issuers of the Approvals of `request`, and the (issuer, subject) of
    each contract whose RequestID is `request`, read from the SwarmState."""
    approvers, results = [], []
    for entry in (await swarmstate.entries(c, timeout=DEADLINE)).values():
        if entry["Type"] == APPROVAL:
            a = entry["Object"]["Approval"]
            if a["RequestID"] == request:
                approvers.append(a["Issuer"])
        elif entry["Type"] == CONTRACT:
            k = entry["Object"]["Contract"]
            if k.get("RequestID") == request:
                results.append((k["Issuer"], k["Subject"]))
    return approvers, results


async def main():
    doc = load()
    f = doc["facts"]["register_privileged"]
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
        approvers, results = await naming(c, request)

    want = base64.b64encode(hashlib.sha256(f["nonce"].encode()).digest()).decode()
    assert body["RegistrantHash"] == want, (
        f"the request holds registrant hash {body['RegistrantHash']!r}; want "
        f"the SHA-256 of the driver's nonce {want!r}")
    assert status == "fulfilled", f"the request reads {status!r}; want fulfilled"
    assert n1["identity"] in approvers and n2["identity"] not in approvers, (
        f"the request was approved by {approvers}; want node1 {n1['identity']} "
        "and never node2: node2 is a Member with register_self_approve off")
    assert results == [(n2["identity"], app)], (
        f"the contracts naming the request are {results}; want node2's "
        f"hosted identity contract node2 {n2['identity']} -> {app}")
    print("oracle: node1 approved node2's registration, node2 approved nothing, "
          "and node2 minted the app the token names")


asyncio.run(main())
