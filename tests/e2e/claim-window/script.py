#!/usr/bin/env python3
"""Driver: on an unclaimed node, auth.sign_contract refuses the claim contract
and its near misses to the node's own session.

A session with node1's token arrives as node1. The signer rule refuses it both
parties of the user→node contract, and no claim exception admits that one
contract while node1 is unclaimed: user.bootstrap and user.join claim a node,
and neither asks this op. The driver asks for the claim contract of a
stranger's key, the same contract issued by an app node1 minted, and four
variants. It claims nothing.

why an issuer whose key node1 does not hold for the stranger: the guard and the
signing that follows are separate steps. A contract the guard admitted would
fail at signing ("sign as issuer: no signing scheme available for key …"); a
refused one fails at the guard naming the party. Every probe must read the
second.

why the driver checks the claim state first: the window the exception used to
open existed only on an unclaimed node, and the runner's states name no such
state. A selection that pulls in a two-node prereq runs this test after the
claim, where the node reads as claimed. The driver fails instead, so the run
reports the order and not astrald.

why node1's token: the step-by-step setup ops run with the node's token
(.ai/system/topics/node-setup.md).
"""
import asyncio
import sys

import astral
from astral.api.auth import Contract, Permit
from astral.errors import AstralError

from lib.claim import claim_contract
from lib.sessionio import load, write_facts

READ = "mod.objects.read_object_action"
# why the generator point: a valid identity whose private key (1) no node stores.
STRANGER = "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"


async def attempt(coro) -> dict:
    """Run one probe; report whether it was refused, and how it read."""
    try:
        await coro
    except AstralError as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    return {"refused": False, "detail": "answered"}


async def state(node) -> str:
    """The node state user.info reports."""
    return (await node.user.info()).state


def with_read(c: Contract) -> Contract:
    """`c` with one more clause, a grantable read; astral-py's Permit encodes
    as astral-go's mod.auth.clause does in binary."""
    return Contract(issuer=c.issuer, subject=c.subject,
                    permits=list(c.permits) + [Permit(action=READ, constraints=None, delegation=0)],
                    expires_at=c.expires_at)


async def main():
    n1 = load()["nodes"]["node1"]
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node:
        before = await state(node)
        if before == "claimed":
            sys.exit(f"driver: user.info answered state {before!r}, so node1 "
                     "is not unclaimed and the probes judge a claimed node — run "
                     "claim-window alone or in main.suite order, before "
                     "bootstrap-user-software-key")

        app = await node.apphost.register()
        claim = claim_contract(STRANGER, n1["identity"])
        probes = {
            "claim, stranger issuer": await attempt(node.auth.sign_contract(claim)),
            "claim issued by the node": await attempt(node.auth.sign_contract(
                claim_contract(n1["identity"], n1["identity"]))),
            "claim issued by an app": await attempt(node.auth.sign_contract(
                claim_contract(app.identity, n1["identity"]))),
            "claim carrying an extra clause": await attempt(
                node.auth.sign_contract(with_read(claim))),
            "claim valid for a century": await attempt(node.auth.sign_contract(
                claim_contract(STRANGER, n1["identity"], hours=876000))),
        }

    async with await astral.connect(n1["endpoint"], token=str(app.token)) as a:
        probes["claim asked by an app as itself"] = await attempt(a.auth.sign_contract(claim))

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node:
        after = await state(node)

    write_facts({"claim_window": {"probes": probes, "unclaimed_after": after}})
    print("driver: " + ", ".join(f"{k}: {v['detail'][:60]}" for k, v in probes.items()))


asyncio.run(main())
