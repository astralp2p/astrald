"""How a test registers an app with `apphost.register` and a registrant nonce.

`register` is the one call a driver makes to register an app under a name, with
a nonce or without one. The node files a registration request that holds the
SHA-256 of the nonce, and a later call that presents the same nonce while the
request is open re-attaches to it and receives a token of the same app. A call
without a nonce, or with another one, files a request of its own (astral-go
`api/user` `ApphostRegisterIdentityRequest`, RegistrantHash).

why a raw query: the astral-py `apphost.register` this suite pins sends no
`nonce` argument. When it does, only this body changes.

why `RemoteError` on a refusal: the drivers and oracles that judge a refusal
read `.message` for the node's own text, as they do for `lib/swarm.adopt`.
"""
from urllib.parse import urlencode

from astral.errors import RemoteError

from lib import jsonops

OP = "apphost.register"
REQUEST = "mod.apphost.register_request"


async def register(client, name: str, nonce: str | None = None, **kw) -> dict:
    """`apphost.register` on the node `client` is connected to; the token.

    The token is the JSON object the node answers: `Identity`, `Token` and
    `ExpiresAt`. `name` is the app's own claim, a display field of the request
    for the approver. `kw` go to the query: `timeout`. A refusal raises
    `RemoteError` with the node's own text.
    """
    args = {"nonce": nonce} if nonce else {}
    qs = f"{OP}?" + urlencode({**args, "in": "json", "out": "json"})
    body = {"Type": REQUEST, "Object": {"Name": name}}
    try:
        return await jsonops.value(client, qs, body, **kw)
    except jsonops.OpError as e:
        raise RemoteError(str(e), query=qs) from None
