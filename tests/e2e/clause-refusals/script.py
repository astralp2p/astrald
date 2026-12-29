#!/usr/bin/env python3
"""Driver: ask node1 for contracts and contract requests that carry a clause
the clause rule refuses, one clause at a time.

`auth.sign_contract` and `apphost.request_contract` both apply
`auth.ValidateClause` (astral-go `api/auth/validate_clause.go`). The first
applies it to a contract the caller wants signed, the second, as "requested",
to each clause an app asks its host for.

The driver acts and judges nothing. On node1 it registers three apps for the User.
For each clause in CASES:

- as the User, asks `auth.sign_contract` for a contract from the User to the
  User with that clause alone. The User may sign both parties, so the clause is
  the only reason to refuse it;
- as the first app, asks `apphost.request_contract` for that clause alone,
  and stops waiting after PENDING seconds: a refusal answers at once, and a
  call still open then has filed its request.

Then it lists the contract requests open for the first app, grants the second
one valid clause (the control of `apphost.request_contract`) and signs one
valid contract as the User (the control of `auth.sign_contract`).

Last, the clause of a derived action, one whose authorizer asks a role
(DERIVED): the User asks `auth.sign_contract` for it, and the third app asks
`apphost.request_contract` for it. Nothing in the clause rule refuses it
(astral-docs `protocols/auth/README.md`, "Kinds of type": every registered
action type may be a clause), so the contract is signed. The request is refused
all the same, since no approver can grant the action.

why raw JSON for the request: astral-py binds no `apphost.request_contract`,
and `lib/clauses.py` sends the node's own JSON form of a clause.
why astral-py's Clause for the contract: it encodes as astral-go's
`mod.auth.clause` does, constraints included.
"""
import asyncio

import astral
from astral.api.auth import Clause, Contract
from astral.errors import AstralError
from astral.object import Bundle
from astral.types import Identity, Time

from lib import clauses, jsonops
from lib.sessionio import load, write_facts

READ = "mod.objects.read_object_action"
MEMBER = "mod.user.swarm_member_role"
HOSTED = "mod.apphost.hosted_identity_role"
NODE_READ = "mod.vfs.read_action"
ROLE_CHECK = "mod.auth.role_check"
UNKNOWN = "mod.nope.action"
# why this action: services.advertise_service_action is the derived action
# astral-docs names (`protocols/services/README.md`); its authorizer asks the
# hosted identity role for the actor.
DERIVED = "mod.services.advertise_service_action"
# why: a refusal answers at once, so a call still open after this long has
# filed its request and waits for an approver.
PENDING = 5
HOUR = 3600 * 10**9

# name -> (type, delegation, constrained). `constrained` hangs one identity on
# the clause as its constraints.
CASES = {
    "role at Delegation 1": (MEMBER, 1, False),
    "hosting role at Delegation 1": (HOSTED, 1, False),
    "role at Delegation 0": (MEMBER, 0, False),
    "unknown type": (UNKNOWN, 0, False),
    "bare role check": (ROLE_CHECK, 0, False),
    "constraints on an action that takes none": (READ, 0, True),
    "no constraints on an action that needs them": (NODE_READ, 0, False),
    "no type": ("", 0, False),
}


def wire_clause(typ: str, delegation: int, constrained: bool, user: str) -> dict:
    """The node's JSON envelope of a clause, as `apphost.request_contract` reads it."""
    obj = {"Type": typ, "Delegation": delegation}
    if constrained:
        obj["Constraints"] = [{"Type": "identity", "Object": user}]
    return {"Type": clauses.CLAUSE, "Object": obj}


def contract(user: Identity, typ: str, delegation: int, constrained: bool) -> Contract:
    """A contract from `user` to `user` with one clause."""
    constraints = Bundle([user]) if constrained else None
    return Contract(issuer=user, subject=user,
                    clauses=[Clause(type=typ, constraints=constraints, delegation=delegation)],
                    expires_at=Time(Time.now() + 10 * HOUR))


async def attempt(coro) -> dict:
    """Run one probe; report whether it was refused, and how it read. A probe
    cut short by its own deadline was not refused: its detail is `pending`."""
    try:
        got = await coro
    except (AstralError, jsonops.OpError) as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    except asyncio.TimeoutError:
        return {"refused": False, "detail": "pending"}
    return {"refused": False, "detail": "answered", "answer": got}


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    facts = doc["facts"]
    user_id = facts["user_id"]
    user = Identity.from_json(user_id)

    out = {"sign": {}, "request": {}}
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        app = await u.apphost.register(name="clause-refusals")
        app_id = str(app.identity)
        control_app = await u.apphost.register(name="clause-refusals-control")
        derived_app = await u.apphost.register(name="clause-refusals-derived")
        derived_id = str(derived_app.identity)

        for name, (typ, delegation, constrained) in CASES.items():
            r = await attempt(u.auth.sign_contract(contract(user, typ, delegation, constrained)))
            r["signed_both"] = (not r["refused"] and r.pop("answer").issuer_sig is not None)
            out["sign"][name] = r

        for name, (typ, delegation, constrained) in CASES.items():
            r = await attempt(asyncio.wait_for(clauses.request_contract(
                n1["endpoint"], str(app.token), [wire_clause(typ, delegation, constrained, user_id)]), PENDING))
            r.pop("answer", None)
            out["request"][name] = r

        # why before the control: a refused call that still filed a request
        # would show here, and the control files the first one.
        out["open_requests"] = len(await clauses.open_requests(u, app_id))

        # the control of both ops: the same calls with a clause the rule admits
        signed = await u.auth.sign_contract(contract(user, READ, 0, False))
        out["sign_control"] = {"both_signed": signed.issuer_sig is not None and signed.subject_sig is not None}
        # why an app of its own: a node that filed the refused requests has the
        # first app at its cap, and the control must not read that.
        granted = await attempt(clauses.grant(n1["endpoint"], str(control_app.token),
                                              str(control_app.identity), facts["user_token"], [READ]))
        answer = granted.pop("answer", None)
        if answer is not None:
            granted["subject"] = answer["Contract"]["Subject"]
            granted["clauses"] = [c["Type"] for c in answer["Contract"]["Clauses"]]
        out["request_control"] = granted

    # the derived action: signed, and refused as a request
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        r = await attempt(u.auth.sign_contract(contract(user, DERIVED, 0, False)))
        r["signed_both"] = (not r["refused"] and r.pop("answer").issuer_sig is not None)
        out["derived"] = {"sign": r}
        out["derived"]["request"] = await attempt(asyncio.wait_for(clauses.request_contract(
            n1["endpoint"], str(derived_app.token), [wire_clause(DERIVED, 0, False, user_id)]), PENDING))
        out["derived"]["request"].pop("answer", None)
        out["derived"]["open_requests"] = len(await clauses.open_requests(u, derived_id))

    out["app"] = app_id
    out["control_app"] = str(control_app.identity)
    out["derived_app"] = derived_id
    write_facts({"clause_refusals": out})
    shape = ", ".join(f"{k}: sign {'refused' if out['sign'][k]['refused'] else 'SIGNED'}, "
                      f"request {'refused' if out['request'][k]['refused'] else 'ANSWERED'}"
                      for k in CASES)
    print(f"driver: {shape}")


asyncio.run(main())
