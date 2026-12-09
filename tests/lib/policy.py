"""How a test points an admission policy at a delegate, or clears it.

One call per setter op a driver uses. `identity` and `operation` name the
delegate the node asks; both empty clear it, which restores the module's config
value. `delegate_timeout` is the op's own `timeout` argument in Go's duration
syntax, how long the node waits for one answer from the delegate; empty leaves
the node's default. The query's own `timeout` and `target` go in `kw`.

why a raw query: astral-py dropped its policy setter clients with the legacy
sweep (ba9149d), and the node still serves the ops
(mod/user/src/op_set_swarm_policy.go, mod/apphost/src/op_set_app_register_policy.go).

why `RemoteError` on a refusal: the drivers and oracles that judge a refusal
catch the class the astral-py client raised and read `.message`, as for
lib/swarm.py.
"""
from urllib.parse import urlencode

from astral.errors import RemoteError

from lib import jsonops


async def set_swarm_join_policy(client, identity: str = "", operation: str = "",
                                delegate_timeout: str = "", **kw) -> None:
    """`user.set_swarm_join_policy`: the delegate that decides a join request."""
    await _set(client, "user.set_swarm_join_policy", identity, operation,
               delegate_timeout, kw)


async def set_contract_accept_policy(client, identity: str = "", operation: str = "",
                                     delegate_timeout: str = "", **kw) -> None:
    """`user.set_contract_accept_policy`: the delegate that decides a contract
    `user.accept_contract` activates."""
    await _set(client, "user.set_contract_accept_policy", identity, operation,
               delegate_timeout, kw)


async def set_app_register_policy(client, identity: str = "", operation: str = "",
                                  delegate_timeout: str = "", **kw) -> None:
    """`apphost.set_app_register_policy`: the delegate that decides an app
    registration."""
    await _set(client, "apphost.set_app_register_policy", identity, operation,
               delegate_timeout, kw)


async def _set(client, op: str, identity: str, operation: str,
               delegate_timeout: str, kw: dict) -> None:
    """Send `op` with the arguments given, the empty ones left out; the node's
    refusal raises `RemoteError` with its own text."""
    args = {"identity": identity, "operation": operation,
            "timeout": delegate_timeout}
    qs = f"{op}?" + urlencode({k: v for k, v in args.items() if v} | {"out": "json"})
    try:
        await jsonops.value(client, qs, **kw)
    except jsonops.OpError as e:
        raise RemoteError(str(e), query=qs) from None
