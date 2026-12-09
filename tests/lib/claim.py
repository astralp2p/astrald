"""How a test claims a node, and the claim contract it probes the guard with.

A node is claimed by `user.bootstrap`, which makes the node's own User, or by
`user.join`, which makes it a member of a swarm (lib/swarm.py `admit`).
`bootstrap` is the one call a driver makes for the first.

The claim contract is a Privileged membership from a user to the node: the one
contract the claim rule of `auth.sign_contract` (astrald
`mod/auth/src/sign_contract_guard.go`, `IsNodeClaim`) signs for an unclaimed
node. `claim-window` and `sign-contract-guard` probe that rule, so they build
the contract the way a remote peer does, with the one permit of the tier
(astral-go `user.NewMembership`), and ask the node to sign it.
"""
from astral.api.auth import Contract, Permit
from astral.types import Identity, Time

from lib import jsonops

PRIVILEGED = "mod.user.privileged_member_action"
# The validity a membership gets by default (astrald `mod/user/module.go`,
# DefaultContractValidity). The rule signs a claim that expires within it and
# an hour more, for a client clock that runs ahead.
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
                    permits=[Permit(action=PRIVILEGED, constraints=None, delegation=0)],
                    expires_at=Time(Time.now() + hours * HOUR))


async def new_claim_contract(c, *, user, hours: int = DEFAULT_HOURS) -> Contract:
    """`claim_contract` from `user` to the node `c` is connected to.

    why whoami: the session carries the node's own token, so it answers the
    node's identity.
    """
    return claim_contract(user, await c.apphost.whoami(), hours)
