#!/usr/bin/env python3
"""Driver: auth.sign_contract signs only as parties the caller may act as.

The op signs a contract as its issuer and as its subject with keys node1
holds. Each party passes the signer rule crypto.sign_hash applies: the
caller's own key, never the node's key as the node itself, or a key the caller
holds mod.shell.sudo_action for. A query from a peer is answered "origin not
allowed" before any of that.

The driver acts and judges nothing. On node1 it registers an app for the
User and asks for seven contracts: the User's own (the control), one naming
the app as subject for the User, two the app asks in the User's name as
issuer and as subject, the claim contract asked by node1's own token on the
claimed node, and one in node1's own name asked by node1's token and by an
anonymous session. Over the link it asks node1 for the User's own contract from
node2, with node2's own token.
"""
import asyncio

import astral
from astral.api.auth import Contract, Permit, SignedContract
from astral.errors import AstralError, ProtocolError, QueryTimeout
from astral.types import Identity, Time

from lib.claim import claim_contract
from lib.sessionio import load, write_facts

# why a deadline: a query that is never routed hangs rather than answering, and
# the client's default is 60 s. apphost-origin settled on 15 for the same reason.
DEADLINE = 15
# why: the op answers a refused origin as soon as it accepts the query, and
# reads its contract only when it admits the query.
QUIET = 2
# why a grantable action: a contract that carries one is valid, so the signer
# rule is the only reason a probe is refused.
READ = "mod.objects.read_object_action"


def contract(issuer, subject) -> Contract:
    """A contract from `issuer` to `subject` with one READ clause.

    why astral-py's Permit: it encodes as astral-go's mod.auth.clause does in
    binary (Type, Constraints, Delegation), and astral-py names no Clause.
    """
    return Contract(issuer=issuer, subject=subject,
                    permits=[Permit(action=READ, constraints=None, delegation=0)],
                    expires_at=Time(Time.now() + 3600 * 10**9))


async def attempt(coro) -> dict:
    """Run one probe; report whether it was refused, and how it read."""
    try:
        signed = await coro
    except AstralError as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    return {"refused": False, "detail": "signed",
            "both_signed": signed.issuer_sig is not None and signed.subject_sig is not None}


async def sign_if_read(c, body: Contract, **kw) -> SignedContract:
    """auth.sign_contract for one contract, sent only to an op that waits for it.

    why: the op answers a refused origin before it reads a contract and closes
    its channel, and a later write by the caller fails (astral-docs
    core-definitions/op.md). Over the link that write can take the answer with
    it: node2's relay ends both directions when the write fails, and the caller
    reads an end with no answer.
    why it still compares with the control: an op that admits the query
    answers nothing until it reads a contract, so after QUIET seconds of
    silence the contract is sent, and the op answers it without an eos.
    """
    async with c.stream("auth.sign_contract", **kw) as s:
        try:
            answer = await s.first(timeout=QUIET)
        except QueryTimeout:
            await s.send(body, timeout=DEADLINE)
            answer = await s.first(timeout=DEADLINE)
    if not isinstance(answer, SignedContract):
        raise ProtocolError(f"auth.sign_contract: answered {answer!r}")
    return answer


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    facts = doc["facts"]
    user = Identity.from_json(facts["user_id"])
    node1 = Identity.from_json(n1["identity"])

    probes = {}
    async with await astral.connect(n1["endpoint"], token=facts["user_token"]) as u:
        app = await u.apphost.register()
        claim = claim_contract(user, n1["identity"])
        control = await attempt(u.auth.sign_contract(contract(user, user)))
        probes["user names the app as subject"] = await attempt(
            u.auth.sign_contract(contract(user, app.identity)))

    async with await astral.connect(n1["endpoint"], token=str(app.token)) as a:
        probes["app forges user→app"] = await attempt(
            a.auth.sign_contract(contract(user, app.identity)))
        probes["app names the user as subject"] = await attempt(
            a.auth.sign_contract(contract(app.identity, user)))

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as n:
        probes["node token asks the claim on a claimed node"] = await attempt(
            n.auth.sign_contract(claim))
        probes["node token asks the node key"] = await attempt(
            n.auth.sign_contract(contract(node1, app.identity)))

    # why: a session without a token reaches the gate's tokenless list only,
    # so apphost refuses it before the guard is asked.
    async with await astral.connect(n1["endpoint"]) as anon:
        probes["anonymous asks the node key"] = await attempt(
            anon.auth.sign_contract(contract(node1, app.identity)))

    # why a sibling over the link: the User signs this very contract on node1
    # (the control), so the caller and its origin are the only difference.
    # why node2's own token and not a User token minted on node2: relaying as the
    # User ends for every member, and then node1 rejects that query before the op
    # answers its origin.
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c2:
        probes["a sibling over the link"] = await attempt(sign_if_read(
            c2, contract(user, user), target=n1["identity"], timeout=DEADLINE))

    write_facts({"sign_guard": {"control": control, "probes": probes,
                                "app_token": str(app.token)}})
    shape = ", ".join(f"{k}: {'refused' if v['refused'] else 'SIGNED'}"
                      for k, v in probes.items())
    print(f"driver: control {control['detail']}; {shape}")


asyncio.run(main())
