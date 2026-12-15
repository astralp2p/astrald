#!/usr/bin/env python3
"""Oracle: the appointed manager answers on ma1 with the key each answer names.

- ma2's join: the manager's answer as=user is a signature whose Signer is the
  User, and the membership ma2's join answered carries it;
- the app's contract request: ma1 and ma2 list it `fulfilled`, and each holds
  ma1's Approval of it, the host link from ma1 to ma2 and the app link from
  ma2 to the app, each once;
- ma3's join: the manager's approval as=node answered `no power`; its decline
  as=user answered the User's Decline, which ma1 holds; ma2's answer sent
  over the link answered `origin not allowed: network`, and the other app's
  answered `no power`. ma1 holds no Approval of the request, no Decline but
  the User's, no signature of the User on ma3's membership and no membership
  of ma3.

It reads each node's set with the node's own token, and reads it again
SETTLE seconds later, so an entry that arrives late fails it too.
"""
import asyncio
import time

import astral

from lib import joinreq, swarmstate
from lib.sessionio import load

APPROVAL = "mod.user.signed_approval"
PROPOSAL = "mod.user.signed_contract_proposal"
CONVERGE = 30.0    # a contract reaches a member by the sync
SETTLE = 5.0
POLL = 0.5
NO_POWER = "no power"
NETWORK = "origin not allowed: network"


async def read(node: dict) -> tuple:
    """The requests node lists and its entries, read with its own token."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return await swarmstate.requests(c), await swarmstate.entries(c)


def status_of(requests: list, request_id: str) -> str | None:
    return next((s for id_, s, _ in requests if id_ == request_id), None)


def contracts(entries: dict, request_id: str) -> list:
    """(issuer, subject) of every contract in entries that names request_id."""
    return [(d["Object"]["Contract"]["Issuer"], d["Object"]["Contract"]["Subject"])
            for d in entries.values() if d["Type"] == joinreq.CONTRACT
            and d["Object"]["Contract"].get("RequestID") == request_id]


def answers(entries: dict, kind: str, field: str, request_id: str) -> list:
    """The issuers of every Approval or Decline in entries of request_id."""
    return [d["Object"][field]["Issuer"] for d in entries.values()
            if d["Type"] == kind and d["Object"][field]["RequestID"] == request_id]


def user_signatures_on(entries: dict, user: str, request_id: str) -> list:
    """The signatures of user on a proposal of a contract for request_id."""
    out = []
    for d in entries.values():
        if d["Type"] != joinreq.SIGNATURE or d["Object"]["Signer"] != user:
            continue
        p = entries.get(d["Object"]["ProposalID"])
        if p and p["Type"] == PROPOSAL and \
                p["Object"]["ContractProposal"]["Contract"].get("RequestID") == request_id:
            out.append(d["Object"])
    return out


def check_chain(name: str, requests: list, entries: dict, f: dict, ma1: str, ma2: str) -> None:
    rid, app = f["contract_request"]["request_id"], f["contract_request"]["app"]
    assert status_of(requests, rid) == "fulfilled", (
        f"{name} lists the app's request {rid} as {status_of(requests, rid)}; want fulfilled")
    assert ma1 in answers(entries, APPROVAL, "Approval", rid), (
        f"{name} holds Approvals of {rid} by {answers(entries, APPROVAL, 'Approval', rid)}; "
        "want ma1's, the node key's answer")
    links = contracts(entries, rid)
    assert sorted(links) == sorted([(ma1, ma2), (ma2, app)]), (
        f"{name} holds the contracts {links} for {rid}; want the host link ma1 → ma2 "
        "and the app link ma2 → app, each once")


def check_second_join(entries: dict, f: dict, ma3: str) -> None:
    rid, user = f["second_join"], f["user"]
    approvals = answers(entries, APPROVAL, "Approval", rid)
    declines = answers(entries, joinreq.DECLINE, "Decline", rid)
    signed = user_signatures_on(entries, user, rid)
    joined = [d for d in entries.values() if d["Type"] == joinreq.CONTRACT
              and d["Object"]["Contract"]["Subject"] == ma3
              and [p["Action"] for p in d["Object"]["Contract"]["Permits"]] == [joinreq.MEMBER]]
    assert approvals == [] and declines == [user] and signed == [] and joined == [], (
        f"ma1 holds for ma3's request {rid}: Approvals by {approvals}, Declines by "
        f"{declines}, the User's signatures {signed} and ma3's memberships {joined}; "
        "want only the User's Decline")


def refused_with(fact: dict, text: str) -> bool:
    return fact["refused"] and text in fact["detail"]


async def main():
    doc = load()
    f = doc["facts"]["manager_answers"]
    ma1, ma2, ma3 = (doc["nodes"][n] for n in ("ma1", "ma2", "ma3"))
    user = f["user"]

    answer, membership = f["join"]["answer"], f["join"]["membership"]
    assert answer.get("Signer") == user, (
        f"the manager's approval as=user of ma2's join answered {answer}; want the User's signature")
    c = membership["Contract"]
    assert (c["Issuer"], c["Subject"]) == (user, ma2["identity"]) and \
        membership["IssuerSig"] == answer["Sig"], (
            f"ma2 joined with {membership}; want the User's membership of ma2 that "
            "carries the manager's answer")

    assert refused_with(f["as_node"], NO_POWER), (
        f"the manager's approval as=node of ma3's join answered {f['as_node']}; want {NO_POWER!r}")
    decline = f["decline"]
    assert not decline["refused"] and decline["answer"]["Decline"]["Issuer"] == user and \
        decline["answer"]["Decline"]["RequestID"] == f["second_join"], (
            f"the manager's decline as=user answered {decline}; want the User's Decline of "
            f"{f['second_join']}")
    assert refused_with(f["over_link"], NETWORK), (
        f"ma2's answer sent to ma1 over the link answered {f['over_link']}; want {NETWORK!r}")
    assert refused_with(f["other_app"], NO_POWER), (
        f"the other app's answer on ma1 answered {f['other_app']}; want {NO_POWER!r}")

    nodes = (("ma1", ma1), ("ma2", ma2))
    deadline = time.monotonic() + CONVERGE
    while True:
        try:
            for name, node in nodes:
                requests, entries = await read(node)
                check_chain(name, requests, entries, f, ma1["identity"], ma2["identity"])
            break
        except AssertionError:
            if time.monotonic() >= deadline:
                raise
            await asyncio.sleep(POLL)

    await asyncio.sleep(SETTLE)
    for name, node in nodes:
        requests, entries = await read(node)
        check_chain(name, requests, entries, f, ma1["identity"], ma2["identity"])
        if name == "ma1":
            check_second_join(entries, f, ma3["identity"])
    print("oracle: the manager approved ma2's join with the User's key and the app's request "
          "with ma1's, and ma3's join holds only the User's Decline")


asyncio.run(main())
