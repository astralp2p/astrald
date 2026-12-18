#!/usr/bin/env python3
"""Driver: set up a node, and join one to it, from sessions without a token.

The driver acts and judges nothing. On claimer it first probes the
step-by-step setup ops, then previews the User with
user.derive_identity -generate, claims the node with user.bootstrap and the
same words, and probes what a token-less session reaches afterwards. On joiner
it joins claimer's swarm with user.join from a session without a token, while
the User answers the request on claimer with the token the claim returned, then
asks to join again without a token and with joiner's own.

why jsonops: astral-py has no binding for user.derive_identity, user.bootstrap
or user.join, and the ops' JSON form is the node's own.
"""
import asyncio

import astral
from astral.errors import AstralError

from lib import joinreq, jsonops, swarm
from lib.sessionio import load, write_facts

# The step-by-step setup ops; they run with the node's token.
STEP_BY_STEP = ("bip137sig.new_entropy", "bip137sig.seed", "bip137sig.derive_key",
                "crypto.public_key", "objects.store", "auth.sign_contract")
# why a deadline: a query that is never routed hangs rather than answering, and
# the client's default is 60 s.
DEADLINE = 30
# why a minute: the join waits for the User's answer, which waits for the
# joiner's signature on the carrier's proposal.
JOIN_WINDOW = 60


async def attempt(coro) -> dict:
    """Run one probe; report whether it was refused, and how it read."""
    try:
        answer = await coro
    except (AstralError, jsonops.OpError, TimeoutError) as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    return {"refused": False, "detail": "answered", "answer": answer}


async def state(c) -> dict:
    """The node state user.info reports, or how the probe was refused."""
    r = await attempt(c.user.info())
    if not r["refused"]:
        r["state"] = r.pop("answer").state
    return r


async def probe_unclaimed(c) -> dict:
    """What a token-less session reaches on the unclaimed node, besides setup."""
    probes = {op: await attempt(jsonops.value(c, f"{op}?out=json")) for op in STEP_BY_STEP}
    probes["user.info"] = await state(c)
    return probes


async def claim(c) -> dict:
    """Preview the User and claim the node with the same words."""
    preview = await jsonops.value(c, "user.derive_identity?generate=true&out=json")
    words = {"Type": "string16", "Object": preview["Mnemonic"]}
    claimed = await jsonops.value(c, "user.bootstrap?in=json&out=json", words)
    return {"preview": preview["Identity"], "words": len(preview["Mnemonic"].split()),
            "claimed": claimed["Identity"], "token": claimed["Token"],
            "mnemonic_in_claim": claimed["Mnemonic"]}


async def probe_claimed(c) -> dict:
    """What a token-less session reaches on the claimed node."""
    return {
        "user.info": await attempt(c.user.info()),
        "apphost.register": await attempt(c.apphost.register()),
        "user.derive_identity": await attempt(
            jsonops.value(c, "user.derive_identity?generate=true&out=json")),
        "shell.spec": await attempt(c.shell.spec()),
        "apphost.list_tokens": await attempt(c.apphost.list_tokens()),
    }


async def register_app(c, endpoint: str) -> dict:
    """Register an app, which holds no admin right; list tokens and ask whoami
    with no caller, as the app."""
    app = await jsonops.value(
        c, "apphost.register?in=json&out=json",
        body={"Type": "mod.apphost.register_request",
              "Object": {"Name": "token-less-setup"}})
    async with await astral.connect(endpoint, token=app["Token"]) as a:
        tokens = await attempt(a.apphost.list_tokens())
        who = await a.apphost.whoami(caller=None)
    return {"app": app["Identity"], "list_tokens": tokens["detail"],
            "list_tokens_refused": tokens["refused"], "whoami": str(who)}


async def join(joiner: dict, claimer: dict, user_token: str, user_id: str) -> dict:
    async with await astral.connect(joiner["endpoint"]) as c:      # anonymous
        before = await state(c)
        # why joinreq.admit with no token: the joiner is the session without
        # one, and the User answers on claimer, which carries the join.
        joined = await attempt(joinreq.admit(
            claimer, user_token, {**joiner, "token": None}, JOIN_WINDOW))
        after = await attempt(c.user.info())
        again_anon = await attempt(jsonops.value(
            c, f"user.join?node={claimer['identity']}&out=json", timeout=DEADLINE))
    # why the node token as well: the distribution gate refuses user.join to a
    # token-less session, so a session with a token is the one that reaches the
    # op's own refusal there.
    async with await astral.connect(joiner["endpoint"], token=joiner["token"]) as c:
        again = await attempt(jsonops.value(
            c, f"user.join?node={claimer['identity']}&out=json", timeout=DEADLINE))
        # why the carrier's membership: a join the carrier issues roots in the
        # User by the carrier's own membership, which the joiner holds.
        rooted = await attempt(joinreq.memberships(c, claimer["identity"], user_id))
    contract = joined.pop("answer", None) or {}
    inner = contract.get("Contract") or contract
    info = after.pop("answer", None)
    return {"before": before, "joined": joined, "again": again, "again_anon": again_anon,
            "issuer": inner.get("Issuer", ""), "subject": inner.get("Subject", ""),
            "user_after": str(info.contract.contract.issuer) if info else "",
            "rooted_in_user": len(rooted.get("answer") or []),
            "after": after}


async def main():
    nodes = load()["nodes"]
    claimer, joiner = nodes["claimer"], nodes["joiner"]

    async with await astral.connect(claimer["endpoint"]) as c:     # anonymous
        unclaimed = await probe_unclaimed(c)
        claimed = await claim(c)
        probes = await probe_claimed(c)
        app = await register_app(c, claimer["endpoint"])
    async with await astral.connect(claimer["endpoint"], token=claimed["token"]) as u:
        claimed["token_whoami"] = str(await u.apphost.whoami())

    await swarm.link(claimer, joiner)
    joined = await join(joiner, claimer, claimed["token"], claimed["claimed"])

    for r in list(probes.values()) + list(unclaimed.values()):
        r.pop("answer", None)
    write_facts({"token_less_setup": {"unclaimed": unclaimed, "claim": claimed, "probes": probes,
                                      "app": app, "join": joined}})
    print(f"driver: claimed {claimed['claimed']}; joiner joined: "
          f"{joined['joined']['detail']}; second join: {joined['again']['detail']}")


asyncio.run(main())
