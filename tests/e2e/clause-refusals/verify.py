#!/usr/bin/env python3
"""Oracle: both ops refused each clause the clause rule refuses, and only those.

The controls first: a node that signs and files nothing would satisfy every
refusal. The User signed a contract with a valid clause, and the app was
granted one through `apphost.request_contract` (the driver's answer is checked
for the app, the clause and no other), by an app that asked for nothing else.

Then each refusal must be the clause rule's own and read as its text says
(astral-docs `protocols/auth/README.md`, "Kinds of type"; `auth.sign_contract`
and `apphost.request_contract`), never as the signer guard (`authorize ...`) or
a missing key (`sign as ...`): the User may sign the contracts of the probes,
so the clause is their only fault. A role at Delegation 0 is the one clause
`auth.sign_contract` signs and `apphost.request_contract` refuses.

The derived action is a valid clause that no approver can grant: its contract is
signed and its request is refused.

Last, node1's own state, read here as the User: no request is open for the app
that asked for the refused clauses, nor for the app that asked for the derived
action.
"""
import asyncio

import astral

from lib import clauses
from lib.sessionio import load

ROLE = "a role is not delegable"
# name -> (sign detail, request detail); None where the op takes the clause
EXPECTED = {
    "role at Delegation 1": ("mod.user.swarm_member_role: " + ROLE,
                             "mod.user.swarm_member_role: a role is not requestable"),
    "hosting role at Delegation 1": ("mod.apphost.hosted_identity_role: " + ROLE,
                                     "mod.apphost.hosted_identity_role: a role is not requestable"),
    "role at Delegation 0": (None, "mod.user.swarm_member_role: a role is not requestable"),
    "unknown type": ("mod.nope.action: unknown type", "mod.nope.action: unknown type"),
    "bare role check": ("mod.auth.role_check: a bare role check is not a role",
                        "mod.auth.role_check: a bare role check is not a role"),
    "constraints on an action that takes none": (
        "mod.objects.read_object_action: takes no constraints",
        "mod.objects.read_object_action: takes no constraints"),
    "no constraints on an action that needs them": (
        "mod.vfs.read_action: requires constraints", "mod.vfs.read_action: requires constraints"),
    "no type": ("missing type", "missing type"),
}
READ = "mod.objects.read_object_action"
DERIVED = "mod.services.advertise_service_action"
# what a refusal must not read like: the signer guard, or a key the node lacks
NOT_THE_RULE = ("authorize ", "sign as ")


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    facts = doc["facts"]
    f = facts["clause_refusals"]

    assert f["sign_control"]["both_signed"], (
        "the User was refused a contract with a valid clause: auth.sign_contract "
        "signs for no one, so the refusals below prove nothing")
    c = f["request_control"]
    assert not c["refused"] and (c.get("subject"), c.get("clauses")) == (f["control_app"], [READ]), (
        f"apphost.request_contract answered {c} for a valid clause, "
        f"want the app's link with {READ} alone")

    for op in ("sign", "request"):
        assert set(f[op]) == set(EXPECTED), f"{op} probes ran: {sorted(f[op])}"

    for name, (sign, request) in EXPECTED.items():
        r = f["sign"][name]
        if sign is None:
            assert not r["refused"] and r["signed_both"], (
                f"auth.sign_contract, {name}: {r['detail']!r}, want both signatures "
                "(a role at Delegation 0 is a valid clause)")
        else:
            want = f"invalid contract: invalid clause: {sign}"
            assert r["refused"] and not r["signed_both"], (
                f"auth.sign_contract signed a contract with a clause the rule refuses: {name}")
            assert want in r["detail"], f"auth.sign_contract, {name}: {r['detail']!r}, want {want!r}"
            assert not any(m in r["detail"] for m in NOT_THE_RULE), (
                f"auth.sign_contract, {name}: {r['detail']!r} reads as the signer's refusal, not the clause rule's")

        r = f["request"][name]
        want = f"OpError: invalid clause: {request}"
        assert r["refused"], f"apphost.request_contract accepted the clause: {name}"
        assert r["detail"] == want, f"apphost.request_contract, {name}: {r['detail']!r}, want {want!r}"

    d = f["derived"]
    assert not d["sign"]["refused"] and d["sign"]["signed_both"], (
        f"auth.sign_contract, derived action: {d['sign']['detail']!r}, want both signatures")
    want = f"OpError: invalid clause: {DERIVED}: no approver can grant it"
    assert d["request"] == {"refused": True, "detail": want}, (
        f"apphost.request_contract, derived action: {d['request']}, want {want!r}")

    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        refused = await clauses.open_requests(u, f["app"])
        derived = await clauses.open_requests(u, f["derived_app"])
    assert f["open_requests"] == 0 and not refused, (
        f"node1 holds {len(refused)} open contract request(s) for the app whose clauses were all "
        f"refused (the driver counted {f['open_requests']}), want none")
    assert not derived, (
        f"node1 holds {len(derived)} open contract request(s) for the app that asked for the "
        "derived action, want none")

    print(f"oracle: {len(EXPECTED)} clauses refused by apphost.request_contract and "
          f"{sum(1 for v in EXPECTED.values() if v[0])} by auth.sign_contract with the "
          "clause rule's text, nothing filed for them; the derived action signed and its request refused")


asyncio.run(main())
