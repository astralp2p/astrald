"""The claim contract a setup ceremony asks a node for.

A claim is a Privileged membership from the user to the node:
`user.new_node_contract` with `tier=privileged_member`. The op builds a plain
member without the argument, and the claim rule of `auth.sign_contract`
(astrald `mod/auth/src/sign_contract_guard.go`, `IsNodeClaim`) admits a
Privileged membership only.

why a raw query: the astral-py `user.new_node_contract` wrapper this suite
pins sends no `tier` argument.
"""
from astral import querystring
from astral.api.auth import Contract

OP = "user.new_node_contract"
PRIVILEGED = "privileged_member"


async def new_claim_contract(c, *, user, duration: str | None = None) -> Contract:
    """The unsigned claim contract from `user` to the node `c` is connected to."""
    params = {"user": str(user), "tier": PRIVILEGED}
    if duration is not None:
        params["duration"] = duration
    answer = await c.call_one(querystring.build(OP, params))
    if not isinstance(answer, Contract):
        raise TypeError(f"{OP} answered {type(answer).__name__}; want a contract")
    return answer
