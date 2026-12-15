#!/usr/bin/env python3
"""Oracle: acting as the User works and an active contract exists.

Ported from netsim bootstrap-user-software-key/verify.sh: whoami must equal
the user id; user.info succeeding IS the proof of an active contract (it
rejects with code 2 when none is active). The contract is node1's Membership
with the member permit and both powers, and the only contract from the user to
node1 in its SwarmState; node1 is the only member of its swarm, and nobody is
expelled.

why facts and not ops: the oracle reads what the node answers about itself
(its contract, its roster, its bans), so it holds for any way the node was
claimed.
"""
import asyncio

import astral

from lib import joinreq
from lib.sessionio import load

# why one contract: the claim is one Membership, which carries the member
# permit and one permit per power (api/user/membership.go).
CLAIM = ["mod.user.member_action", "mod.user.manage_swarm_action",
         "mod.user.manage_user_data_action"]


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    user_id = doc["facts"]["user_id"]
    user_token = doc["facts"]["user_token"]
    assert user_id and user_token, "bootstrap facts missing"

    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        who = await c.apphost.whoami()
        assert str(who) == user_id, f"whoami {who} != user {user_id}"
        info = await c.user.info()
        assert str(info.user_id) == user_id, (
            f"contract issuer {info.user_id} != user {user_id}")
        assert str(info.node_id) == n1["identity"], (
            f"contract subject {info.node_id} != node {n1['identity']}")
        actions = [p.action for p in info.contract.contract.permits]
        assert actions == CLAIM, f"contract permits {actions}, not {CLAIM}"
        held = await joinreq.contracts(c, n1["identity"], user_id)
        assert len(held) == 1, f"node1 holds {len(held)} contracts of the user; want the claim alone"
        members = {str(m.identity) for m in await c.user.swarm_status()
                   if m.identity is not None}
        assert members == {n1["identity"]}, (
            f"swarm members {sorted(members)}, not node1 alone")
        bans = await c.user.list_expelled()
        assert not bans, f"{len(bans)} expulsions on a node nobody was expelled from"
    print("oracle: user identity active, contract issuer/subject/permits correct, "
          "node1 the only member, no expulsion")


asyncio.run(main())
