"""How a test brings a node into the User's swarm.

`admit` is the one call every driver makes to put a node in. A node joins by
`user.join` through the carrier, and the User answers the request the carrier
files with `user.answer_request` (lib/joinreq.py), so a driver that calls
`admit` waits for both and gets the membership the join answers.

why a raw query: astral-py binds no `user.answer_request` and no
`user.swarm_requests`, and a typed read of `mod.auth.signed_contract` fails
against an astrald whose Contract differs from the one astral-py declares. The
node's own JSON form reads whatever the node writes, so the answer is the
`Object` of the JSON envelope (lib/jsonops.py): `answer["Contract"]["Issuer"]`,
`["Subject"]`, `["Permits"]`, and the two signatures.

why `RemoteError` on a refusal: the node's error_message raised it from the
astral-py client, and the drivers and oracles that judge a refusal catch it,
read `.message` and name its class. `jsonops.OpError` is none of that, so the
helper raises what the client raised. A transport or routing fault still
raises the astral-py exception it always did.

why `adopt` stays: `user.adopt` is still an op of the node and the selftests
pin the query `adopt` sends; no scenario sends it since concurrent-adoption
races joins.

why `link`: a loopback world has no discovery, so a node learns a peer's
endpoint from the driver before it joins through that peer.
"""
from urllib.parse import urlencode

import astral
from astral.errors import RemoteError

from lib import joinreq, jsonops

OP = "user.adopt"
# why: a join waits for the User's answer, and the answer waits for the joiner
# to sign; a minute is the join scenarios' own deadline (join-pending-setup).
JOIN_WINDOW = 60.0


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


async def link(x: dict, y: dict) -> None:
    """Each of the session-view nodes `x` and `y` learns the other's endpoint,
    with its own token."""
    for a, b in ((x, y), (y, x)):
        async with await astral.connect(a["endpoint"], token=a["token"]) as c:
            await c.nodes.add_endpoint(b["identity"], b["lan_endpoint"], experimental=True)


async def admit(carrier: dict, joiner: dict, user_token: str,
                tier: str = "member", timeout: float = JOIN_WINDOW) -> dict:
    """`joiner` joins through `carrier` and the User answers on `carrier`; the
    signed membership the join answers.

    `carrier` and `joiner` are session-view nodes: the joiner calls `user.join`
    as itself, so the call needs its endpoint and its token. `user_token` is
    the token the answer goes out with: the User's, or a probe's own when the
    test checks that the answer is refused. `timeout` bounds the wait for the
    membership. A refusal of the join or of the answer raises `RemoteError`.
    """
    if not isinstance(joiner, dict):
        raise TypeError(f"admit: {joiner!r} cannot join as itself; pass its session node")
    try:
        return await joinreq.admit(carrier, user_token, joiner, timeout, tier)
    except jsonops.OpError as e:
        qs = f"user.join?node={carrier['identity']}&tier={tier}"
        raise RemoteError(str(e), query=qs) from None
