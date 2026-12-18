"""How a test brings a node into the User's swarm.

`admit` is the one call every driver makes to put a node in. A node joins by
`user.join` through the carrier, and the issuer of its membership answers the
request the carrier files with `user.answer_request` (lib/joinreq.py), so a
driver that calls `admit` waits for both and gets the membership the join
answers. The issuer is the carrier node when it holds the manager role, as the
User's key node does from `user.bootstrap`, and the join asks for no power or
for manage_user_data alone; it is the User otherwise.

`introduce` makes two nodes of the User's swarm that hold none of each
other's membership meet, as the User on one of them: no join, no push, one
read of the other's SwarmState.

`adopt` is the other way in: the User calls `user.adopt` on a member for a
fresh node, and the member asks the node to join through it. The call is one
query. On the member that holds the User's key it is also the answer of the
membership's issuer, so it returns the membership; on a member without the key
it waits for the answer a driver gives on a node that holds it
(`joinreq.answer_join`).

why a raw query: astral-py binds no `user.answer_request` and no
`user.swarm_requests`, and a typed read of `mod.auth.signed_contract` fails
against an astrald whose Contract differs from the one astral-py declares. The
node's own JSON form reads whatever the node writes, so the answer is the
`Object` of the JSON envelope (lib/jsonops.py): `answer["Contract"]["Issuer"]`,
`["Subject"]`, `["Clauses"]`, and the two signatures.

why `RemoteError` on a refusal: the node's error_message raised it from the
astral-py client, and the drivers and oracles that judge a refusal catch it,
read `.message` and name its class. `jsonops.OpError` is none of that, so the
helper raises what the client raised. A transport or routing fault still
raises the astral-py exception it always did.

why `link`: a loopback world has no discovery, so a node learns a peer's
endpoint from the driver before it joins through that peer.

why `await_host`: a member admits a query relayed in an app's name, and
answers a discovery carried in it, only once it holds the app's hosted identity
contract. The contract reaches the member by the swarm state sync alone, so a
driver that registers an app and calls across the link or follows with
reach=swarm at once races the sync. `await_host` is the counterpart of
`AwaitHost` in tests/e2e/internal/swarm.
"""
import asyncio

import astral
from astral.errors import RemoteError

from lib import joinreq, jsonops

# why: a join waits for the User's answer, and the answer waits for the joiner
# to sign; a minute is the join scenarios' own deadline (join-pending-setup).
JOIN_WINDOW = 60.0

# why: the swarm state sync delivers a hosted identity contract to a member a
# moment after its host indexes it; 30 s is the scenarios' own bound for it.
SYNC_WAIT = 30.0
HOST_POLL = 0.25


async def link(x: dict, y: dict) -> None:
    """Each of the session-view nodes `x` and `y` learns the other's endpoint,
    with its own token."""
    for a, b in ((x, y), (y, x)):
        async with await astral.connect(a["endpoint"], token=a["token"]) as c:
            await c.nodes.add_endpoint(b["identity"], b["lan_endpoint"], experimental=True)


async def admit(carrier: dict, joiner: dict, user_token: str,
                powers: str = "", timeout: float = JOIN_WINDOW) -> dict:
    """`joiner` joins through `carrier`, asking for `powers` (a comma list of
    `manage_swarm` and `manage_user_data`, empty for the Membership alone), and
    the issuer of the membership answers on `carrier`; the signed membership
    the join answers.

    `carrier` and `joiner` are session-view nodes: the joiner calls `user.join`
    as itself, so the call needs its endpoint and its token. `user_token` is
    the token the answer goes out with: the User's, or a probe's own when the
    test checks that the answer is refused. `timeout` bounds the wait for the
    membership. A refusal of the join or of the answer raises `RemoteError`.
    """
    if not isinstance(joiner, dict):
        raise TypeError(f"admit: {joiner!r} cannot join as itself; pass its session node")
    try:
        return await joinreq.admit(carrier, user_token, joiner, timeout, powers)
    except jsonops.OpError as e:
        qs = f"user.join?node={carrier['identity']}&powers={powers}"
        raise RemoteError(str(e), query=qs) from None


async def introduce(node: dict, user_token: str, identity: str, **kw) -> None:
    """The User asks the session-view `node` to meet `identity`; returns on the
    ack, which comes once `node` counts `identity` as a member.

    `user_token` is the User's token on `node`, which holds the User's key.
    `identity` is an identity or a name `node` resolves. `kw` goes to the
    query: `timeout=` bounds the wait, `target=` routes the query to another
    node over the link. A refusal raises `RemoteError`.
    """
    qs = f"user.introduce?identity={identity}"
    async with await astral.connect(node["endpoint"], token=user_token) as c:
        try:
            await jsonops.value(c, qs + "&out=json", **kw)
        except jsonops.OpError as e:
            raise RemoteError(str(e), query=qs) from None


async def adopt(carrier: dict, user_token: str, joiner: dict,
                powers: str = "", timeout: float = JOIN_WINDOW) -> dict:
    """The User calls `user.adopt` on `carrier` for `joiner`, with `powers`;
    the signed membership the call answers.

    `carrier` and `joiner` are session-view nodes, and the call asks only for
    the joiner's identity and the powers. `user_token` is the token the call
    goes out with on `carrier`: the User's. `timeout` bounds the wait for the
    membership, and `TimeoutError` ends it; the client leaves then, which ends
    the call on the node. A refusal raises `RemoteError`.
    """
    qs = f"user.adopt?node={joiner['identity']}&powers={powers}"
    try:
        async with await astral.connect(carrier["endpoint"], token=user_token) as c:
            try:
                return await asyncio.wait_for(jsonops.value(c, qs + "&out=json"), timeout)
            except asyncio.TimeoutError:
                raise TimeoutError(f"{carrier['identity']} did not answer user.adopt of "
                                   f"{joiner['identity']} within {timeout:.0f} s") from None
    except jsonops.OpError as e:
        raise RemoteError(str(e), query=qs) from None


async def hosts(node: dict, app: str) -> list:
    """The nodes `apphost.hosts` on the session-view `node` names for `app`,
    asked with the node's token."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        docs = await jsonops.stream(c, f"apphost.hosts?app={app}&out=json")
    return [d["Object"] for d in docs]


async def await_host(peer: dict, app: str, host: str, timeout: float = SYNC_WAIT) -> None:
    """Wait until `apphost.hosts` on the session-view `peer` names `host` for
    `app`. A refusal of the op is read again; `TimeoutError` once `timeout`
    passes."""
    deadline = asyncio.get_running_loop().time() + timeout
    while True:
        named, err = [], None
        try:
            named = await hosts(peer, app)
        except jsonops.OpError as e:
            err = e
        if host in named:
            return
        if asyncio.get_running_loop().time() >= deadline:
            raise TimeoutError(f"apphost.hosts on {peer['identity']} named {named} (err {err}) "
                               f"for {app}, not {host}, within {timeout} s")
        await asyncio.sleep(HOST_POLL)
