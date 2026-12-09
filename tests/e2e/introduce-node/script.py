#!/usr/bin/env python3
"""Driver: claim a node with the User's words after `first` is gone, and ask the swarm to take it.

The driver acts and judges nothing. It continues introduce-node-setup's
world, where `first`, the node that generated the words, is stopped. It
appoints a manager on the fresh `replacement`, claims it with the same words
as the manager, and records what `member`, `sibling` and `replacement` list
right after. It asks for user.introduce as the User on `replacement`, then
user.info across the link both ways with each node's own token: from
`replacement` of `member`, and from `member` of `replacement`. Last, it waits
a window in which a push of the contract of `replacement` would have reached
`member`.

why jsonops: astral-py has no binding for sys.register_manager or
user.bootstrap, and the ops' JSON form is the node's own. user.introduce is
asked by name: the node has no such op, and the query must be refused.
"""
import asyncio
import time

import astral
from astral.errors import AstralError

from lib import jsonops
from lib.sessionio import load, write_facts

MANAGER = {"Type": "mod.sys.register_manager_request", "Object": {"Name": "manager"}}
# why a deadline: a query that is never routed hangs rather than answering, and
# the client's default is 60 s.
DEADLINE = 30
# why a window: the first query across a link dials it, and a dial that fails
# for any other reason than the refusal is asked again.
CONVERGE = 60.0
POLL = 1.0
# why a hold: the push of a contract and the sync after it took seconds, so a
# swarm that still lists nothing of `replacement` after the hold has been given
# no contract of it.
HOLD = 20.0


def connect(node: dict, token: str | None = "node"):
    """A session on node: its node token by default, another token, or none."""
    return astral.connect(node["endpoint"], token=node["token"] if token == "node" else token)


async def members(node: dict) -> set:
    async with await connect(node) as c:
        return {str(m.identity) for m in await c.user.swarm_status() if m.identity is not None}


async def ask_introduce(c, node: str) -> dict:
    """What user.introduce naming node answered, or how the query was refused."""
    try:
        docs = await jsonops.call(c, f"user.introduce?identity={node}&out=json", timeout=DEADLINE)
    except AstralError as e:
        return {"refused": True, "detail": f"{type(e).__name__}: {e}"}
    if docs and docs[0]["Type"] == "error_message":
        return {"refused": True, "detail": docs[0]["Object"]}
    return {"refused": False, "types": [d["Type"] for d in docs]}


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


async def main():
    doc = load()
    n, swarm = doc["nodes"], doc["facts"]["introduce_swarm"]
    member, sibling, replacement = (n[k] for k in ("member", "sibling", "replacement"))

    replaced = await claim_replacement(replacement, member, swarm["words"])
    before = {k: sorted(await members(n[k])) for k in ("member", "sibling", "replacement")}

    async with await connect(replacement, replaced["Token"]) as u:
        introduce = await ask_introduce(u, member["identity"])
    cross = await cross_info(member, replacement)
    await asyncio.sleep(HOLD)

    write_facts({"introduce_node": {
        "replacement_user": replaced["Identity"], "before": before,
        "introduce": introduce, "cross_info": cross}})
    print(f"driver: replacement claimed for {replaced['Identity']}; "
          f"user.introduce answered {introduce.get('types') or introduce.get('detail')}")


asyncio.run(main())
