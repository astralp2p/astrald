#!/usr/bin/env python3
"""Oracle: acting as the User works and an active contract exists.

Ported from netsim bootstrap-user-software-key/verify.sh: whoami must equal
the user id; user.info succeeding IS the proof of an active contract (it
rejects with code 2 when none is active). The active contract is node1's
Membership; the SwarmState of node1 holds the three contracts of the claim
from the user to node1, a Membership, a ManageSwarmAction and a
ManageUserDataAction contract, with one expiry; node1 is the only member of
its swarm, and nobody is expelled.

why facts and not ops: the oracle reads what the node answers about itself
(its contract, its roster, its bans), so it holds for any way the node was
claimed.
"""
import asyncio

import astral

from lib import swarmstate
from lib.sessionio import load

# why one permit: a Membership carries exactly the member permit
# (api/user/membership.go), and a management contract one management permit
# (api/user/management.go).
MEMBER = "mod.user.member_action"
CLAIM = [MEMBER, "mod.user.manage_swarm_action", "mod.user.manage_user_data_action"]
CONTRACT = "mod.auth.signed_contract"


async def claim_of(c, user: str, node: str) -> list:
    """The contracts from `user` to `node` in the SwarmState of the node `c`
    is connected to."""
    return [e["Object"]["Contract"] for e in (await swarmstate.entries(c)).values()
            if e["Type"] == CONTRACT
            and e["Object"]["Contract"]["Issuer"].lower() == user.lower()
            and e["Object"]["Contract"]["Subject"].lower() == node.lower()]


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
        assert actions == [MEMBER], (
            f"contract permits {actions}, not the member permit alone")
        claim = await claim_of(c, user_id, n1["identity"])
        permits = sorted([p["Action"] for p in k["Permits"]] for k in claim)
        assert permits == sorted([a] for a in CLAIM), (
            f"the claim holds the permits {permits}; want {CLAIM}, one each")
        expiries = {k["ExpiresAt"] for k in claim}
        assert len(expiries) == 1, f"the claim expires at {sorted(expiries)}; want one expiry"
        members = {str(m.identity) for m in await c.user.swarm_status()
                   if m.identity is not None}
        assert members == {n1["identity"]}, (
            f"swarm members {sorted(members)}, not node1 alone")
        bans = await c.user.list_expelled()
        assert not bans, f"{len(bans)} expulsions on a node nobody was expelled from"
    print("oracle: user identity active, the claim is a Membership, ManageSwarm "
          "and ManageUserData from the user to node1, node1 the only member, "
          "no expulsion")


asyncio.run(main())
