#!/usr/bin/env python3
"""Oracle: one nonce is one app, and no other call receives its token.

The driver's record first: the two calls with nonce A answered two tokens of
one app, and the call with nonce B and the two calls with no nonce each
answered an app of its own. Then node1 itself, with its own token:

- each token authenticates as the app its call was answered;
- node1 lists two tokens of nonce A's app and one of each other app;
- node1's SwarmState holds four registration requests node1 filed under the
  name, each fulfilled: one with the hash of nonce A, one with the hash of
  nonce B, and two with none. A call with nonce A that filed a request of its
  own, or a call without a nonce that re-attached, shows here.
"""
import asyncio
import base64
import hashlib

import astral

from lib import jsonops
from lib.sessionio import load

REQUESTS = "user.swarm_requests?out=json"
REGISTRATION = "mod.user.signed_apphost_register_identity_request"
DEADLINE = 30


def registrant_hash(nonce: str | None) -> str:
    """A request's RegistrantHash for nonce as JSON writes it, or "" for none."""
    if not nonce:
        return ""
    return base64.b64encode(hashlib.sha256(nonce.encode()).digest()).decode()


async def filed(c, node: str, name: str) -> list:
    """(status, request) of each registration request `node` filed under
    `name`, from user.swarm_requests: an entry ID, a status and a request per
    request."""
    docs = await jsonops.stream(c, REQUESTS, timeout=DEADLINE)
    out = []
    for _, status, req in zip(docs[0::3], docs[1::3], docs[2::3]):
        if req["Type"] != REGISTRATION:
            continue
        body = req["Object"]["ApphostRegisterIdentityRequest"]
        if body["FiledBy"] == node and body["Name"] == name:
            out.append((status["Object"], body))
    return out


def check_record(f: dict) -> dict:
    """call -> the app identity it was answered."""
    t = f["tokens"]
    apps = {call: tok["identity"] for call, tok in t.items()}
    assert apps["again"] == apps["first"], (
        f"a second call with nonce A was answered app {apps['again']}, not "
        f"{apps['first']}: it did not re-attach to its request")
    assert t["again"]["token"] != t["first"]["token"], (
        "the re-attaching call was answered the first call's token, not one of its own")
    others = [apps[c] for c in ("other", "bare", "bare_again")]
    assert len({apps["first"], *others}) == 4, (
        f"apps {apps}: a call with nonce B or with no nonce was answered "
        "another call's app")
    return apps


async def check_node(n1: dict, f: dict, apps: dict) -> None:
    for call, tok in f["tokens"].items():
        async with await astral.connect(n1["endpoint"], token=tok["token"]) as a:
            who = str(await a.apphost.whoami())
        assert who == tok["identity"], (
            f"the token of the {call} call authenticates as {who}, not {tok['identity']}")

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        listed = [str(t.identity) for t in await c.apphost.list_tokens()]
        requests = await filed(c, n1["identity"], f["name"])
    counts = {call: listed.count(app) for call, app in apps.items()}
    want = {"first": 2, "again": 2, "other": 1, "bare": 1, "bare_again": 1}
    assert counts == want, f"node1 lists tokens per call {counts}; want {want}"

    statuses = sorted(status for status, _ in requests)
    assert statuses == ["fulfilled"] * 4, (
        f"node1 filed {len(requests)} request(s) under {f['name']!r} with "
        f"statuses {statuses}; want 4, each fulfilled")
    hashes = sorted(r["RegistrantHash"] or "" for _, r in requests)
    n = f["nonces"]
    want_hashes = sorted(registrant_hash(n[c])
                         for c in ("first", "other", "bare", "bare_again"))
    assert hashes == want_hashes, (
        f"the requests hold registrant hashes {hashes}; want {want_hashes}: "
        "one per nonce, and none for a call without one")


async def main():
    doc = load()
    f = doc["facts"]["register_reattach"]
    apps = check_record(f)
    await check_node(doc["nodes"]["node1"], f, apps)
    print("oracle: one app per nonce, two tokens of it, four requests filed, "
          "and no call answered another call's app")


asyncio.run(main())
