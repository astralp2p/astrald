#!/usr/bin/env python3
"""Oracle: a ManageSwarm holder brought ha-c in with its node key, and its
ban voided ha-c.

- (1) the Membership ha-a's call answered names ha-a as its issuer, ha-c as
  its subject and the member permit alone; ha-u's set holds its proposal,
  signed by ha-a and never by the User; the roster of each of the four
  nodes listed ha-c;
- (3) the carry ha-b called on ha-a ended with ha-b's own Membership from the
  User; ha-a's set held no Membership of ha-b that ha-a issued, and neither
  ha-u's nor ha-b's set holds one; the app's user.adopt on ha-a read
  `not permitted`, and ha-b's sent over the link
  `origin not allowed: network`;
- (4) within LEAVE seconds of the oracle's start neither ha-u nor ha-b lists
  ha-a or ha-c, and ha-c reads itself `unclaimed` in user.info.

It reads each node with the node's own token.
"""
import asyncio
import time

import astral

from lib import joinreq, swarmstate
from lib.sessionio import load

PROPOSAL = "mod.user.signed_contract_proposal"
NO_PERMIT = "not permitted"
NETWORK = "origin not allowed: network"
CONVERGE = 30.0    # an entry reaches a member by the sync
LEAVE = 60.0       # the ban reaches every node and ha-c leaves
POLL = 0.5


def permits(signed: dict) -> list:
    return [p["Action"] for p in signed["Contract"]["Permits"]]


def proposal_signers(entries: dict, subject: str, request_id: str) -> list | None:
    """The signers of every proposal in entries of the contract to subject
    for request_id, or None when entries hold no such proposal."""
    ids = [id_ for id_, d in entries.items() if d["Type"] == PROPOSAL
           and d["Object"]["ContractProposal"]["Contract"]["Subject"] == subject
           and d["Object"]["ContractProposal"]["Contract"].get("RequestID") == request_id]
    if not ids:
        return None
    return [d["Object"]["Signer"] for d in entries.values()
            if d["Type"] == joinreq.SIGNATURE and d["Object"]["ProposalID"] in ids]


async def read_entries(node: dict) -> dict:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return await swarmstate.entries(c)


async def roster(node: dict) -> list:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return sorted(str(m.identity) for m in await c.user.swarm_status())


async def state(node: dict) -> str:
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return str((await c.user.info()).state)


async def until(check, seconds: float):
    """Run the coroutine `check` until it raises no AssertionError; raise its
    last one once `seconds` pass."""
    deadline = time.monotonic() + seconds
    while True:
        try:
            return await check()
        except AssertionError:
            if time.monotonic() >= deadline:
                raise
            await asyncio.sleep(POLL)


async def main():
    doc = load()
    f = doc["facts"]["holder_adopt"]
    u, a, b, c = (doc["nodes"][n] for n in ("ha-u", "ha-a", "ha-b", "ha-c"))
    user = f["user"]

    # 1. the holder issued ha-c's Membership with its node key
    m = f["adopted"]
    assert (m["Contract"]["Issuer"], m["Contract"]["Subject"], permits(m)) == \
        (a["identity"], c["identity"], [joinreq.MEMBER]), (
            f"ha-a's user.adopt answered {m}; want a Membership from ha-a to ha-c "
            "with the member permit alone")
    request_id = m["Contract"]["RequestID"]

    async def proposal_signed():
        signers = proposal_signers(await read_entries(u), c["identity"], request_id)
        assert signers is not None and a["identity"] in signers and user not in signers, (
            f"ha-u holds for ha-c's request {request_id} proposals signed by {signers}; "
            "want ha-a's signature and none of the User")
    await until(proposal_signed, CONVERGE)
    for name, r in f["rosters"].items():
        assert c["identity"] in r, f"{name} listed {r} after the adoption; want ha-c among them"

    # 3. a member, an app and a caller over the link get nothing from ha-a
    carry = f["carry"]
    assert not carry["refused"] and carry["answer"], (
        f"ha-b's user.carry_join on ha-a answered {carry}; want ha-b's Membership")
    last = carry["answer"][-1]
    assert last["Type"] == joinreq.CONTRACT and \
        (last["Object"]["Contract"]["Issuer"], last["Object"]["Contract"]["Subject"]) == \
        (user, b["identity"]) and permits(last["Object"]) == [joinreq.MEMBER], (
            f"ha-b's carry on ha-a ended with {last}; want ha-b's own Membership from the User")
    assert f["a_issued_b"] == [], (
        f"ha-a held the Memberships {f['a_issued_b']} of ha-b that it issued; want none")
    for name, node in (("ha-u", u), ("ha-b", b)):
        async with await astral.connect(node["endpoint"], token=node["token"]) as s:
            held = await joinreq.memberships(s, b["identity"], a["identity"])
        assert held == [], f"{name} holds the Memberships {held} of ha-b from ha-a; want none"
    assert f["app_adopt"]["refused"] and NO_PERMIT in f["app_adopt"]["detail"], (
        f"the app's user.adopt on ha-a answered {f['app_adopt']}; want {NO_PERMIT!r}")
    assert f["link_adopt"]["refused"] and NETWORK in f["link_adopt"]["detail"], (
        f"ha-b's user.adopt sent to ha-a over the link answered {f['link_adopt']}; "
        f"want {NETWORK!r}")

    # 4. the ban of the holder voids ha-c
    async def dropped():
        for name, node in (("ha-u", u), ("ha-b", b)):
            r = await roster(node)
            assert a["identity"] not in r and c["identity"] not in r, (
                f"{name} lists {r} after the ban of ha-a; want neither ha-a nor ha-c")
    await until(dropped, LEAVE)

    async def left():
        s = await state(c)
        assert s == "unclaimed", f"ha-c reads itself {s!r} after the ban of ha-a; want unclaimed"
    await until(left, LEAVE)
    print("oracle: ha-a issued ha-c's Membership with its node key and every member counted "
          "ha-c; the User's ban of ha-a voided ha-c, which left the swarm")


asyncio.run(main())
