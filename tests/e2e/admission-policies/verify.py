#!/usr/bin/env python3
"""Oracle: the contract accept policy refused with its documented text,
admitted nothing it refused, and the controls beside the refusals were
answered.

Two kinds of judgement. The driver's record first: every refusal reads as the
policy's own refusal text, and every control was answered, since a refusal
beside a broken op proves nothing. Then what the nodes hold now, asked by the
oracle itself with each node's own token: who claimed whom and the stored
delegate. A refusal that still admitted would otherwise read as a pass.
"""
import asyncio

import astral
from astral.object import Nil

from lib.sessionio import load

# The refusal text node-policies.md's table names for the policy.
CONTRACT = "contract declined"

REFUSALS = {
    "accept_contract_delegate": CONTRACT,
    "accept_contract_config": CONTRACT,
}
CONTROLS = ("set_contract_delegate", "clear_contract_delegate",
            "accept_contract_cleared")


def connect(node: dict, token: str | None = "node"):
    return astral.connect(node["endpoint"],
                          token=node["token"] if token == "node" else token)


def check_record(f: dict) -> None:
    for case, want in REFUSALS.items():
        r = f["refusals"][case]
        assert r["refused"], f"{case}: astrald admitted it ({r['text']}); want {want!r}"
        assert r["error"] == "RemoteError" and r["text"] == want, (
            f"{case}: refused with {r['error']} {r['text']!r}; want the node's {want!r} — "
            "a refusal that is not the policy's says nothing about the policy")
    for case in CONTROLS:
        r = f["controls"][case]
        assert not r["refused"], (
            f"control {case} was refused: {r['error']} {r['text']!r} — the op does not "
            "work here, so the refusals beside it prove nothing")
    assert f["acceptor_after_decline"] == "fresh", (
        f"acceptor read {f['acceptor_after_decline']} after its contract was declined")
    assert f["invitee_after_contract"] == "fresh", (
        f"invitee read {f['invitee_after_contract']} after its config declined a contract")


async def check_invitee(nodes: dict) -> None:
    """The node whose config declines every contract stays unclaimed."""
    async with await connect(nodes["invitee"]) as c:
        assert (await c.user.info()).state == "fresh", "invitee was claimed though it declined"


async def check_acceptor(nodes: dict, f: dict) -> None:
    """The contract acceptor accepted."""
    acceptor = nodes["acceptor"]
    async with await connect(acceptor) as c:
        info = await c.user.info()
        assert info.state == "claimed" and str(info.user_id) == f["acceptor_user"], (
            f"acceptor reads {info.state} for {info.user_id}; want claimed by "
            f"{f['acceptor_user']}")
        path = "/mod/user/policy/contract_accept"
        stored = await c.tree.get(path)
        assert isinstance(stored, Nil), f"{path} holds {stored!r} after the clear"


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["admission"]
    check_record(f)
    await check_invitee(nodes)
    await check_acceptor(nodes, f)
    print(f"oracle: {len(REFUSALS)} refusals read as their policy's, {len(CONTROLS)} "
          "controls answered; invitee stays fresh, and acceptor claimed once its "
          "delegate was cleared")


asyncio.run(main())
