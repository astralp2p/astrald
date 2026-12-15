"""Join requests as a driver or an oracle reads them, and the User's answer.

A node joins through a carrier: `user.join` files a join request in the
carrier's SwarmState, the joiner signs the membership the carrier proposes, and
the call waits until the User answers (`user.answer_request`) and the carrier
hands the membership over. A call that went away leaves the request where it
is, and the next call finds it again.

why raw queries: astral-py binds none of `user.join`'s answer, `user.swarm_requests`,
`user.answer_request` or the SwarmState reads, and the node's own JSON form
(lib/jsonops.py) carries every object whole: a join request is
`{"JoinRequest": {"Joiner", "Carrier", "FiledAt", "Timeout"}, "CarrierSig"}`
and a membership is `{"Contract": {"Issuer", "Subject", "Permits", "RequestID"},
"IssuerSig", "SubjectSig"}`.
"""
import asyncio
import time

import astral

from lib import jsonops, swarmstate

OPEN = "open"
FULFILLED = "fulfilled"

JOIN_REQUEST = "mod.user.signed_join_request"
CONTRACT = "mod.auth.signed_contract"
SIGNATURE = "mod.user.contract_signature"
DECLINE = "mod.user.signed_decline"
MEMBER = "mod.user.member_action"

# why: the user's answer is refused until the carrier's set holds the proposal
# of the membership and the joiner's signature on it, and the sets of the key
# node and the carrier agree after a sync. The refusal crosses the query as
# its text alone.
# note: the prefixes of user.ErrNoJoinProposal and user.ErrJoinerNotSigned
# (mod/user/errors.go), the refusals user.IsNotYetAnswerable matches in Go;
# selftest/test_joinreq.py checks them against that file.
NOT_YET = ("no proposal of the membership", "joiner has not signed")

ANSWER_WINDOW = 60.0
POLL = 0.5


async def join_requests(c, joiner: str) -> list:
    """`(id, status)` of every join request of `joiner` that the node `c` is
    connected to lists, in the order it lists them.

    why the filter: user.swarm_requests lists requests of every kind.
    """
    return [(id_, status) for id_, status, request in await swarmstate.requests(c)
            if request["Type"] == JOIN_REQUEST
            and request["Object"]["JoinRequest"]["Joiner"] == joiner]


async def entries(c) -> list:
    """Every entry of the SwarmState of the node `c` is connected to, as the
    `{"Type", "Object"}` envelopes the node writes. An entry the node lists
    but does not answer raises `jsonops.OpError` (`swarmstate.entries`).
    """
    return list((await swarmstate.entries(c)).values())


async def memberships(c, subject: str, issuer: str) -> list:
    """Every Membership of the SwarmState of the node `c` is connected to that
    `issuer` signed for `subject`: `{"Contract", "IssuerSig", "SubjectSig"}`.

    why the permit: a Membership carries exactly the member permit
    (api/user/membership.go), and the User also issues a claimed node a
    ManageSwarmAction and a ManageUserDataAction contract, one permit each.
    """
    return [doc["Object"] for doc in await entries(c) if doc["Type"] == CONTRACT
            and doc["Object"]["Contract"]["Issuer"] == issuer
            and doc["Object"]["Contract"]["Subject"] == subject
            and [p["Action"] for p in doc["Object"]["Contract"]["Permits"]] == [MEMBER]]


async def signatures(c, signer: str) -> list:
    """Every signature of `signer` on a proposal that the node `c` is connected
    to holds: `{"ProposalID", "Signer", "Sig"}`."""
    return [doc["Object"] for doc in await entries(c)
            if doc["Type"] == SIGNATURE and doc["Object"]["Signer"] == signer]


async def declines(c, request: str) -> list:
    """Every Decline of the request with the entry ID `request` that the node
    `c` is connected to holds: `{"Decline": {"Issuer", "RequestID"}, "IssuerSig"}`.

    why the entries: a Decline never moves the status of its request, so
    user.swarm_requests lists the request open, and the Decline is an entry
    of its own.
    """
    return [doc["Object"] for doc in await entries(c) if doc["Type"] == DECLINE
            and doc["Object"]["Decline"]["RequestID"] == request]


async def join_until(joiner: dict, carrier: dict, seconds: float):
    """`user.join` on `joiner` through `carrier`, as the joiner node itself.

    It answers the membership when the call ends within `seconds`, and None
    when it still waits then: the client leaves, which ends the call on the
    node and keeps its request.
    """
    qs = f"user.join?node={carrier['identity']}&out=json"
    async with await astral.connect(joiner["endpoint"], token=joiner["token"]) as c:
        try:
            return await asyncio.wait_for(jsonops.value(c, qs), seconds)
        except asyncio.TimeoutError:
            return None


def answer_query(id_: str, answer: str, as_: str = "") -> str:
    """The query string of `user.answer_request` for the request with the
    entry ID `id_`: `answer` is approve or decline, and `as_` names the key
    the answer is signed with, node or user. An empty `as_` sends no `as`,
    so the node signs with the kind's own key: the User's for a join or an
    expulsion, the node's for a decline (astrald c7_default)."""
    as_arg = f"&as={as_}" if as_ else ""
    return f"user.answer_request?id={id_}&answer={answer}{as_arg}&out=json"


async def answer_join(key: dict, user_token: str, joiner: str, answer: str = "approve",
                      window: float = ANSWER_WINDOW, as_: str = ""):
    """The User answers the open join request of `joiner` on `key`, the node
    that holds the User's key, and returns the answer the node wrote.

    It waits up to `window` seconds for a request it can answer. `user_token`
    is the User's, or the token of the node's appointed manager, which asks
    the node for the User's signature. `as_` goes to the query
    (`answer_query`).
    """
    deadline = time.monotonic() + window
    async with await astral.connect(key["endpoint"], token=user_token) as c:
        while True:
            for id_, status in await join_requests(c, joiner):
                if status != OPEN:
                    continue
                try:
                    return await jsonops.value(c, answer_query(id_, answer, as_))
                except jsonops.OpError as e:
                    if not any(text in str(e) for text in NOT_YET):
                        raise
            if time.monotonic() >= deadline:
                raise TimeoutError(f"{key['identity']} had no join request of {joiner} to {answer} within {window:.0f} s")
            await asyncio.sleep(POLL)


async def admit(key: dict, user_token: str, joiner: dict, seconds: float,
                carrier: dict | None = None, as_: str = ""):
    """`joiner` joins through `carrier` while the User answers on `key`; the
    membership the join answers.

    The carrier is `key` unless a member that does not hold the User's key
    carries the join: its request reaches `key` through the sync. `as_` goes
    to the answer (`answer_query`).

    why both calls end with this one: a join that failed has nothing for the
    answer to approve, and an answer that was refused leaves the join waiting
    for a membership that never comes. The call that is left would go on
    polling, and could approve the next request the joiner files.
    """
    join = asyncio.ensure_future(join_until(joiner, carrier or key, seconds))
    answer = asyncio.ensure_future(answer_join(key, user_token, joiner["identity"], window=seconds, as_=as_))
    try:
        joined, _ = await asyncio.gather(join, answer)
    finally:
        join.cancel()
        answer.cancel()
        await asyncio.gather(join, answer, return_exceptions=True)
    if joined is None:
        raise TimeoutError(f"{joiner['identity']} did not join through {(carrier or key)['identity']} within {seconds:.0f} s")
    return joined
