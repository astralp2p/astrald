#!/usr/bin/env python3
"""Driver: claim a node with the User's words after `first` is gone, and have the User introduce it.

The driver acts and judges nothing. It continues introduce-node-setup's
world, where `first`, the node that generated the words, is stopped. It
appoints a manager on the fresh `replacement`, claims it with the same words
as the manager, and records what `member`, `sibling` and `replacement` list
right after. Then it asks user.info across the link both ways with each
node's own token: from `replacement` of `member`, and from `member` of
`replacement`.

With the logs of the three nodes tapped, it asks user.introduce of `member`
as the User on `replacement`, waits until the sync has run, and asks for the
introductions that must be refused: of `replacement` itself, of the User, of
the expelled `banned`, and of `sibling` as `member`, whose query reaches
`replacement` over the link.

why jsonops: astral-py has no binding for sys.register_manager or
user.bootstrap, and the ops' JSON form is the node's own.
"""
import asyncio
import time
from contextlib import AsyncExitStack

import astral
from astral.errors import AstralError

from lib import jsonops, swarm
from lib.nodelog import LogTap
from lib.sessionio import load, write_facts

MANAGER = {"Type": "mod.sys.register_manager_request", "Object": {"Name": "manager"}}
# why a deadline: a query that is never routed hangs rather than answering, and
# the client's default is 60 s.
DEADLINE = 30
# why a window: the first query across a link dials it, and a dial that fails
# for any other reason than the refusal is asked again; the sync after an
# introduction reaches the nodes in turn.
CONVERGE = 60.0
POLL = 1.0
TAPPED = ("member", "sibling", "replacement")
# why these needles: objects.push logs every object it receives or rejects
# with its type (mod/objects/src/op_push.go), so a contract pushed to a node
# shows in its log.
PUSHED = ("received mod.auth.signed_contract", "rejected mod.auth.signed_contract")


def connect(node: dict, token: str | None = "node"):
    """A session on node: its node token by default, another token, or none."""
    return astral.connect(node["endpoint"], token=node["token"] if token == "node" else token)


async def members(node: dict) -> set:
    async with await connect(node) as c:
        return {str(m.identity) for m in await c.user.swarm_status() if m.identity is not None}


async def expelled(node: dict) -> set:
    async with await connect(node) as c:
        return {str(e.expulsion.subject) for e in await c.user.list_expelled()
                if e.expulsion is not None and e.expulsion.subject is not None}


async def claim_replacement(replacement: dict, member: dict, words: str) -> dict:
    """Add member's endpoint on replacement, appoint a manager, and claim it with words."""
    # why the endpoint first: the E2E gate opens every op on a fresh node, and
    # its unclaimed list omits nodes.add_endpoint.
    async with await connect(replacement) as c:
        await c.nodes.add_endpoint(member["identity"], member["lan_endpoint"], experimental=True)
        manager = await jsonops.value(c, "sys.register_manager?in=json&out=json", MANAGER)
    async with await connect(replacement, manager["Token"]) as m:
        return await jsonops.value(m, "user.bootstrap?in=json&out=json",
                                   {"Type": "string16", "Object": words})


async def info_of(c, target: str) -> dict:
    """user.info of target as the session's node: the answer, or the refusal.

    A refusal that is not `not permitted` is asked again until the window ends,
    since a dial that failed says nothing about SeeSwarm; the last answer or
    refusal.
    """
    deadline = time.monotonic() + CONVERGE
    while True:
        try:
            i = await c.user.info(target=target, timeout=DEADLINE)
            sc = i.contract.contract if i.contract is not None else None
            return {"answered": True, "state": i.state,
                    "subject": str(sc.subject) if sc is not None else ""}
        except AstralError as e:
            last = {"answered": False, "detail": f"{type(e).__name__}: {e}"}
        if "not permitted" in last["detail"] or time.monotonic() >= deadline:
            return last
        await asyncio.sleep(POLL)


async def cross_info(member: dict, replacement: dict) -> dict:
    """user.info across the link, from each node of the other, as the asking node.

    why each node's own token: relaying as the User ends for every tier, and
    SeeSwarm admits the asking node only once it is a member of the swarm
    asked, which neither is of the other's.
    """
    async with await connect(replacement) as c:
        of_member = await info_of(c, member["identity"])
    async with await connect(member) as c:
        of_replacement = await info_of(c, replacement["identity"])
    return {"replacement_of_member": of_member, "member_of_replacement": of_replacement}


async def attempt(coro) -> dict:
    """Run one introduction; report whether the node refused it, and how it read."""
    try:
        await coro
    except (AstralError, jsonops.OpError) as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    return {"refused": False, "detail": "ack"}


async def synced(n: dict, first: str) -> bool:
    """Whether the tapped nodes list the same four nodes, `first` among them,
    and `replacement` holds the ban of `banned`; false once the window ends.

    why the ban: it reaches `replacement` in the sync that follows `member`, so
    a node that holds it has the set, and the introduction of `banned` is then
    refused as expelled.
    """
    want = {n[k]["identity"] for k in TAPPED} | {first}
    deadline = time.monotonic() + CONVERGE
    while True:
        rosters = [await members(n[k]) for k in TAPPED]
        if all(r == want for r in rosters) and n["banned"]["identity"] in await expelled(n["replacement"]):
            return True
        if time.monotonic() >= deadline:
            return False
        await asyncio.sleep(POLL)


async def refusals(n: dict, user: str, user_token: str) -> dict:
    """The introductions the node must refuse, and how each was refused.

    why `member`'s own token for the last: relaying as the User ends for every
    tier, so the query that reaches `replacement` over the link is the
    member's own, and it arrives with the network origin.
    """
    replacement = n["replacement"]
    async with await connect(n["member"]) as c:
        network = await attempt(jsonops.value(
            c, f"user.introduce?identity={n['sibling']['identity']}&out=json",
            target=replacement["identity"], timeout=DEADLINE))
    return {
        "self": await attempt(swarm.introduce(replacement, user_token, replacement["identity"])),
        "user": await attempt(swarm.introduce(replacement, user_token, user)),
        "expelled": await attempt(swarm.introduce(replacement, user_token, n["banned"]["identity"])),
        "network": network,
    }


async def main():
    doc = load()
    n, swarm_facts = doc["nodes"], doc["facts"]["introduce_swarm"]
    member, replacement = n["member"], n["replacement"]

    replaced = await claim_replacement(replacement, member, swarm_facts["words"])
    before = {k: sorted(await members(n[k])) for k in ("member", "sibling", "replacement")}
    cross = await cross_info(member, replacement)

    async with AsyncExitStack() as stack:
        taps = {k: await stack.enter_async_context(LogTap(n[k])) for k in TAPPED}
        introduce = await attempt(swarm.introduce(replacement, replaced["Token"], member["identity"]))
        in_sync = await synced(n, swarm_facts["first"])
        refused = await refusals(n, replaced["Identity"], replaced["Token"])

    write_facts({"introduce_node": {
        "replacement_user": replaced["Identity"], "before": before, "cross_info": cross,
        "introduce": introduce, "synced": in_sync, "refusals": refused,
        "pushed": {k: [e["text"] for e in t.find(*PUSHED)] for k, t in taps.items()},
        "taps": {k: t.state() for k, t in taps.items()}}})
    print(f"driver: replacement claimed for {replaced['Identity']}; user.info across the link "
          f"refused {[k for k, v in cross.items() if not v['answered']]}; user.introduce of "
          f"member {'refused' if introduce['refused'] else 'acked'}, synced {in_sync}; "
          f"refused {[k for k, v in refused.items() if v['refused']]}")


asyncio.run(main())
