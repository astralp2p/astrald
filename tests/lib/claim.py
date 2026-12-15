"""How a test claims a node, and the claim contract it probes the guard with.

A node is claimed by `user.bootstrap`, which makes the node's own User, or by
`user.join`, which makes it a member of a swarm (lib/swarm.py `admit`).
`bootstrap` is the one call a driver makes for the first.

The claim contract is a Membership from a user to the node that carries both
powers, the contract `user.bootstrap` signs. `auth.sign_contract` has no
exception for it (astrald `mod/auth/src/sign_contract_guard.go`):
`claim-window` and `sign-contract-guard` build it the way a remote peer does,
with the member permit and one permit per power (astral-go
`user.NewMembership`), and ask the node to sign it, to see the signer rule
refuse it.
"""
from astral.api.auth import Contract, Permit
from astral.types import Identity, Time

from lib import jsonops

MEMBER = "mod.user.member_action"
MANAGE_SWARM = "mod.user.manage_swarm_action"
MANAGE_USER_DATA = "mod.user.manage_user_data_action"
# The validity a membership gets by default (astrald `mod/user/module.go`,
# DefaultContractValidity).
DEFAULT_HOURS = 365 * 24
HOUR = 3600 * 10**9


async def bootstrap(c, words: str | None = None) -> dict:
    """`user.bootstrap` on the node `c` is connected to: the node claims
    itself for the User the words derive and answers
    `{"Identity", "Mnemonic", "Token"}`.

    Without `words` the node generates 24 and answers them as `Mnemonic`. A
    claimed node refuses with `jsonops.OpError`.
    """
    if words is None:
        return await jsonops.value(c, "user.bootstrap?generate=true&out=json")
    return await jsonops.value(c, "user.bootstrap?in=json&out=json",
                               {"Type": "string16", "Object": words})


def claim_contract(user, node, hours: int = DEFAULT_HOURS) -> Contract:
    """The unsigned claim contract from `user` to `node`, valid for `hours`."""
    return Contract(issuer=Identity.from_json(str(user)),
                    subject=Identity.from_json(str(node)),
                    permits=[Permit(action=a, constraints=None, delegation=0)
                             for a in (MEMBER, MANAGE_SWARM, MANAGE_USER_DATA)],
                    expires_at=Time(Time.now() + hours * HOUR))
