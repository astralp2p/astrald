"""How a driver gives an app clauses: the app asks its host, the User answers.

An app registers with no contract (`apphost.register`). It asks its host for
clauses with `apphost.request_contract`: the host files a contract request in
its SwarmState and waits, and the call ends with the contract once a node that
may answer has approved the request. `grant` runs the two sides together, the
app's call and the User's `user.answer_request` on a Privileged node, which is
the host itself by default.

Who answers (astrald `mod/user/src/answer_contract.go`):

- By default the User's key (`as=user`), on a node that holds it: the User
  links the host and the host links its app. The host that filed the request
  answers this way too, such as node1 in a one-node world.
- With `as_="node"`, a Privileged node that did not file the request, such as
  node1 for an app on a Member host: node1 links the host and the host links
  its app.

A node with `contract_auto_approve` on in its `apphost.yaml` answers with no
call, as itself or as the User. The harness leaves it off (lib/nodeconfig.py).
A test that turns it on calls `request_contract` alone, and not `grant`.

An answer `as=node` on a Member or Trusted node, or on the host that filed the
request, is refused `no power`. A clause for a role, or for an action that is
not grantable (`auth.ValidateClause` in astral-go), StoreObject among them, is
refused by `apphost.request_contract` at once with `invalid clause`, and no
answer gives it.

why raw queries: astral-py binds neither `apphost.request_contract`,
`user.swarm_requests` nor `user.answer_request`, and the node's own JSON form
(lib/jsonops.py) carries every object whole. A contract request is
`{"ContractRequest": {"FiledBy", "Identity", "Permits", "FiledAt", "Timeout"},
"FiledBySig"}`, whose `Permits` holds clauses, and a clause is `{"Type",
"Delegation", "Constraints"}`.

why the answer polls: the request of an app on a Member host reaches the
answering node through the sync, and a host that already holds a live chain
for the clauses files no request at all.

`object_reader` makes the reader of a sibling's objects on a Member node: an
app of the Member that holds ReadObject and SearchObject through a chain, the
Python form of e2e/internal/appchain.
"""
import asyncio
import time

import astral
from astral.objectid import object_id_of_bytes

from lib import joinreq, jsonops, swarmstate

CONTRACT_REQUEST = "mod.user.signed_contract_request"
CONTRACT = joinreq.CONTRACT
CLAUSE = "mod.auth.clause"
DISCOVER_SERVICE = "mod.services.discover_service_action"
DISCOVERY_SCOPE = "mod.services.discovery_scope"
READ_OBJECT = "mod.objects.read_object_action"
SEARCH_OBJECT = "mod.objects.search_object_action"

# why a minute: the request waits for the sync and for the answer, and a
# minute is the join scenarios' own deadline (lib/swarm.py).
WINDOW = 60.0
POLL = 0.5
# why absent: objects.contains answers false for it once the target admits the
# caller, and an answer is all the wait asks for.
PROBE = str(object_id_of_bytes(b"lib/clauses object_reader probe"))


def clause(action: str) -> dict:
    """The envelope of an unconstrained clause for `action`."""
    return {"Type": CLAUSE, "Object": {"Type": action}}


def discovery_clause(*names: str) -> dict:
    """The envelope of a DiscoverService clause for `names` on any node.

    why scoped: an unconstrained discovery clause covers nothing, and
    `apphost.request_contract` refuses it. No node in the rule is any node.
    """
    scope = {"Type": DISCOVERY_SCOPE, "Object": {"Rules": [{"Nodes": [], "Services": list(names)}]}}
    return {"Type": CLAUSE, "Object": {"Type": DISCOVER_SERVICE, "Constraints": [scope]}}


async def request_contract(endpoint: str, token: str, actions: list[str | dict]) -> dict:
    """`apphost.request_contract` as the app that holds `token` on the node at
    `endpoint`: the signed contract the host answers. An entry of `actions` is
    an action name, asked unconstrained, or a clause envelope such as
    `discovery_clause`.

    An error_message the host sent, or an answer with no contract, raises
    `jsonops.OpError`.
    """
    async with await astral.connect(endpoint, token=token) as c:
        docs = await jsonops.call(c, "apphost.request_contract?in=json&out=json",
                                  [clause(a) if isinstance(a, str) else a for a in actions], eos=True)
    for doc in docs:
        if doc["Type"] == "error_message":
            raise jsonops.OpError(doc["Object"])
    contracts = [doc["Object"] for doc in docs if doc["Type"] == CONTRACT]
    if not contracts:
        raise jsonops.OpError("apphost.request_contract answered no contract")
    return contracts[-1]


async def open_requests(c, app: str) -> list:
    """The entry IDs of the open contract requests for `app` that the node `c`
    is connected to lists."""
    return [id_ for id_, status, request in await swarmstate.requests(c)
            if request["Type"] == CONTRACT_REQUEST and status == joinreq.OPEN
            and request["Object"]["ContractRequest"]["Identity"] == app]


async def answer(endpoint: str, user_token: str, app: str, window: float = WINDOW,
                 as_: str = "user") -> dict:
    """The User approves the open contract request for `app` on the node at
    `endpoint`, signed by the key `as_` names, and the answer the node wrote.

    It waits up to `window` seconds for a request it can approve.
    """
    deadline = time.monotonic() + window
    refusal = None
    async with await astral.connect(endpoint, token=user_token) as c:
        while time.monotonic() < deadline:
            for id_ in await open_requests(c, app):
                try:
                    return await jsonops.value(c, f"user.answer_request?id={id_}&answer=approve&as={as_}&out=json")
                except jsonops.OpError as e:
                    refusal = e
            await asyncio.sleep(POLL)
    raise TimeoutError(f"no contract request for {app} was approved within {window:.0f} s"
                       + (f"; the last answer was refused: {refusal}" if refusal else ""))


async def grant(endpoint: str, token: str, app: str, user_token: str, actions: list[str | dict],
                key_endpoint: str | None = None, window: float = WINDOW, as_: str = "user") -> dict:
    """The app `app`, which holds `token` on the node at `endpoint`, asks its
    host for clauses for `actions` while the User, `user_token`, answers `as_`
    on `key_endpoint` (the host by default); the contract.

    why both calls end with this one: a request that failed has nothing for
    the answer to approve, and an answer that was refused leaves the request
    waiting for a contract that never comes.
    """
    # why the ask waits longer: when no answer comes, the answer's own timeout
    # says why, and the ask's says nothing.
    ask = asyncio.ensure_future(asyncio.wait_for(request_contract(endpoint, token, actions), window + 5))
    reply = asyncio.ensure_future(answer(key_endpoint or endpoint, user_token, app, window, as_))
    try:
        done, _ = await asyncio.wait({ask, reply}, return_when=asyncio.FIRST_COMPLETED)
        if reply in done and reply.exception() is not None:
            raise reply.exception()
        return await ask
    finally:
        ask.cancel()
        reply.cancel()
        await asyncio.gather(ask, reply, return_exceptions=True)


async def object_reader(host: dict, target: dict, user_token: str, name: str) -> str:
    """The token of a new app named `name` on the node `host` that reads the
    objects of the node `target`, returned once `target` answers it.

    The app registers through the host's own token and asks its host for
    ReadObject and SearchObject (`grant`), and the User approves on `target`,
    the node `user_token` is a token of, as `target` (`as=node`).
    `target` heads the chain target → host → app, as in app-chain-reach
    (`appchain.Register` and `App.Request`).

    why an app: a Member node reads no object of a sibling as itself, and its
    app reads one through the chain.
    why the wait: the host signs the app link after the grant, and `target`
    admits the app once the sync brings the link there.
    note: the host link (target → host, both reads at delegation 1) gives the
    host itself both reads wherever `target` heads a chain, so a test that
    calls this leaves a Member that reads objects, and destroys its world.
    """
    async with await astral.connect(host["endpoint"], token=host["token"]) as c:
        app = await c.apphost.register(name=name)
    await grant(host["endpoint"], app.token, str(app.identity), user_token,
                [READ_OBJECT, SEARCH_OBJECT], key_endpoint=target["endpoint"], as_="node")
    await admitted(host["endpoint"], app.token, target["identity"])
    return app.token


async def admitted(endpoint: str, token: str, target: str, window: float = WINDOW) -> None:
    """Wait until the node `target` answers `objects.contains` to the app that
    holds `token` on the node at `endpoint`. The last failure raises
    `TimeoutError` after `window` seconds.
    """
    deadline = time.monotonic() + window
    async with await astral.connect(endpoint, token=token) as c:
        while True:
            try:
                await c.objects.contains("local", PROBE, target=target)
                return
            except astral.errors.AstralError as e:
                if time.monotonic() >= deadline:
                    raise TimeoutError(f"{target} did not answer objects.contains to the app "
                                       f"within {window:.0f} s: {e!r}") from e
            await asyncio.sleep(POLL)
