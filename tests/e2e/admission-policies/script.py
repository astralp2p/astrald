#!/usr/bin/env python3
"""Driver: the contract accept policy refuses, and its control admits.

The driver acts and judges nothing. On `acceptor` it claims step by step
under a contract accept delegate that cannot decide, then without one. On
`invitee`, whose contract accept policy rejects, it asks
`user.accept_contract` by config.
Every answer goes into the `admission` fact; the oracle judges.

why the control beside the refusals: a refusal and a broken op leave the
caller holding the same nothing. A contract accepted once the delegate is
cleared shows the op works in this world, so the refusal is the policy's.

why a delegate that cannot decide: a delegate that answers the wrong object is
the fault a delegated policy meets without any app served on the host, and it
must read as a refusal, never as an admission.

why no swarm join or swarm invite policy: user.join asks neither since the
join goes through a carrier and the user's answer (user.carry_join).
why no app register policy: apphost.register asks none; an approval in
SwarmState decides it (app-register-*).
"""
import asyncio
import time

import astral
from astral.api.crypto import public_key_to_identity
from astral.errors import AstralError, RemoteError

from lib import policy
from lib.claim import new_claim_contract
from lib.sessionio import load, write_facts

# why an answer that is not a decision: every node answers user.info, so the
# delegate is reached and replies, and the reply is an Info, not the policy's
# decision type.
WRONG_OP = "user.info"
# why bounds this small: every refusal here was answered in under 0.03 s live,
# and a delegate is asked at most DELEGATE_TIMEOUT; a client's default is 60 s.
DELEGATE_TIMEOUT = "3s"
DEADLINE = 15


async def attempt(coro) -> dict:
    """Run one step; report whether it was refused, as what, and how long it
    took. A RemoteError keeps the node's own text, unprefixed."""
    t0 = time.monotonic()
    try:
        await coro
    except AstralError as e:
        text = e.message if isinstance(e, RemoteError) else str(e)
        return {"refused": True, "error": type(e).__name__, "text": text,
                "seconds": round(time.monotonic() - t0, 3)}
    return {"refused": False, "error": "", "text": "answered",
            "seconds": round(time.monotonic() - t0, 3)}


def connect(node: dict, token: str | None = "node"):
    return astral.connect(node["endpoint"],
                          token=node["token"] if token == "node" else token)


async def link(a: dict, b: dict) -> None:
    """Each node learns the other's endpoint, with its own token."""
    for x, y in ((a, b), (b, a)):
        async with await connect(x) as c:
            await c.nodes.add_endpoint(y["identity"], y["lan_endpoint"],
                                       experimental=True)


async def claim_contract(c):
    """A User generated on the node, and the claim contract both parties signed."""
    entropy = await c.bip137sig.new_entropy(bits=256)
    seed = await c.bip137sig.seed(await c.bip137sig.mnemonic(entropy))
    key = await c.bip137sig.derive_key(seed, path="m/1791'/0'/0'/0/0")
    await c.objects.store(key)
    uid = str(public_key_to_identity(await c.crypto.public_key(key)))
    signed = await c.auth.sign_contract(await new_claim_contract(c, user=uid))
    return uid, signed


async def acceptor_flow(acceptor, invitee, refusals, controls, facts):
    """The contract accept policy by delegate."""
    async with await connect(acceptor) as c:
        controls["set_contract_delegate"] = await attempt(policy.set_contract_accept_policy(
            c, invitee["identity"], WRONG_OP, delegate_timeout=DELEGATE_TIMEOUT))
        uid, signed = await claim_contract(c)
        refusals["accept_contract_delegate"] = await attempt(
            c.user.accept_contract(signed, timeout=DEADLINE))
        facts["acceptor_after_decline"] = (await c.user.info()).state
        controls["clear_contract_delegate"] = await attempt(policy.set_contract_accept_policy(c))
        controls["accept_contract_cleared"] = await attempt(
            c.user.accept_contract(signed, timeout=DEADLINE))
    facts["acceptor_user"] = uid


async def invitee_flow(invitee, refusals, facts):
    """The contract accept policy by config: invitee's rejects."""
    async with await connect(invitee) as c:
        _, signed = await claim_contract(c)
        refusals["accept_contract_config"] = await attempt(
            c.user.accept_contract(signed, timeout=DEADLINE))
        facts["invitee_after_contract"] = (await c.user.info()).state


async def main():
    nodes = load()["nodes"]
    invitee, acceptor = nodes["invitee"], nodes["acceptor"]

    # why this pair: acceptor asks invitee as a delegate.
    await link(acceptor, invitee)

    refusals, controls, facts = {}, {}, {}
    await acceptor_flow(acceptor, invitee, refusals, controls, facts)
    await invitee_flow(invitee, refusals, facts)

    facts["refusals"], facts["controls"] = refusals, controls
    write_facts({"admission": facts})
    for name, r in {**refusals, **controls}.items():
        print(f"driver: {name}: {r['text']} ({r['seconds']} s)")


asyncio.run(main())
