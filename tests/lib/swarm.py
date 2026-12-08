"""How a test brings a node into the User's swarm.

`admit` is the one call every driver makes to put a node in. Its body is the
`user.adopt` query today. When a node joins by `user.join` and a manager's
answer, only this body changes, and no script is touched again.

why a raw query: astral-py dropped its `user.adopt` client with the legacy
sweep, and a typed read of `mod.auth.signed_contract` fails against an astrald
whose Contract differs from the one astral-py declares. The node's own JSON
form reads whatever the node writes, so the answer is the `Object` of the JSON
envelope (lib/jsonops.py): `answer["Contract"]["Issuer"]`, `["Subject"]`,
`["Permits"]`, and the two signatures.

why `RemoteError` on a refusal: the node's error_message raised it from the
astral-py client, and the drivers and oracles that judge a refusal catch it,
read `.message` and name its class. `jsonops.OpError` is none of that, so the
helper raises what the client raised. A transport or routing fault still
raises the astral-py exception it always did.
"""
from urllib.parse import urlencode

import astral
from astral.errors import RemoteError

from lib import jsonops

OP = "user.adopt"


async def adopt(client, joiner: dict | str, tier: str = "member", **kw) -> dict:
    """`user.adopt` on the node `client` is connected to; the signed contract.

    `joiner` is a session-view node, or the name the node resolves: an alias,
    `.alias`, or an identity. `kw` go to the query: `timeout`, `target`. A
    refusal raises `RemoteError` with the node's own text.
    """
    name = joiner["identity"] if isinstance(joiner, dict) else joiner
    qs = f"{OP}?" + urlencode({"identity": name, "tier": tier, "out": "json"})
    try:
        return await jsonops.value(client, qs, **kw)
    except jsonops.OpError as e:
        raise RemoteError(str(e), query=qs) from None


async def admit(carrier: dict, joiner: dict | str, user_token: str,
                tier: str = "member", **kw) -> dict:
    """The User on `carrier` admits `joiner` into the swarm; the signed contract.

    `carrier` and a node `joiner` are session-view nodes. `user_token` is the
    token the call goes out with: the User's, or a probe's own when the test
    checks that the call is refused. A driver that holds a connection already,
    or sends the query to another node, calls `adopt` with it.
    """
    async with await astral.connect(carrier["endpoint"], token=user_token) as c:
        return await adopt(c, joiner, tier, **kw)
