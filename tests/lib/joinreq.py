"""Join requests as a driver or an oracle reads them, and the User's answer.

A node joins through a carrier: `user.join` files a join request in the
carrier's SwarmState, the joiner signs the membership the carrier proposes, and
the call waits until the User answers (`user.answer_request`) and the carrier
hands the membership over. A call that went away leaves the request where it
is, and the next call finds it again.

why raw queries: astral-py binds none of `user.join`'s answer, `user.swarm_requests`,
`user.answer_request` or the SwarmState reads, and the node's own JSON form
(lib/jsonops.py) carries every object whole: a join request is
`{"JoinRequest": {"Joiner", "Carrier", "Tier", "FiledAt", "Timeout"}, "CarrierSig"}`
and a membership is `{"Contract": {"Issuer", "Subject", "Permits", "RequestID"},
"IssuerSig", "SubjectSig"}`.
"""
import asyncio
import time

import astral

from lib import jsonops

OPEN = "open"
FULFILLED = "fulfilled"

JOIN_REQUEST = "mod.user.signed_join_request"
CONTRACT = "mod.auth.signed_contract"
SIGNATURE = "mod.user.contract_signature"
DECLINE = "mod.user.signed_decline"

# why: the user's answer is refused until the carrier's set holds the proposal
# of the membership and the joiner's signature on it, and the sets of the key
# node and the carrier agree after a sync. The refusal crosses the query as
# its text alone.
NOT_YET = ("no proposal of the membership", "joiner has not signed")

ANSWER_WINDOW = 60.0
POLL = 0.5


async def join_requests(c, joiner: str) -> list:
    """`(id, status)` of every join request of `joiner` that the node `c` is
    connected to lists, in the order it lists them.

    why the triples: user.swarm_requests sends, for each request, its entry
    ID, its status and the request, and lists requests of every kind.
    """
    docs = await jsonops.stream(c, "user.swarm_requests?out=json")
    out = []
    for i in range(0, len(docs) - 2, 3):
        id_, status, request = docs[i:i + 3]
        if (request["Type"] == JOIN_REQUEST
                and request["Object"]["JoinRequest"]["Joiner"] == joiner):
            out.append((id_["Object"], status["Object"]))
    return out


async def entries(c) -> list:
    """Every entry of the SwarmState of the node `c` is connected to, as the
    `{"Type", "Object"}` envelopes the node writes.

    why one read per entry: user.read_swarm_state_entry answers an ID, and the
    sets of a test hold a few dozen entries.
    """
    ids = await jsonops.stream(c, "user.follow_swarm_state?out=json")
    out = []
    for id_ in ids:
        for doc in await jsonops.call(c, f"user.read_swarm_state_entry?id={id_['Object']}&out=json"):
            if doc["Type"] != "error_message":
                out.append(doc)
    return out


async def memberships(c, subject: str, issuer: str) -> list:
    """Every contract of the SwarmState of the node `c` is connected to that
    `issuer` signed for `subject`: `{"Contract", "IssuerSig", "SubjectSig"}`.

    why every contract: a node's SwarmState holds one membership per join of
    the node, and nothing else the User issues to a node.
    """
    return [doc["Object"] for doc in await entries(c) if doc["Type"] == CONTRACT
            and doc["Object"]["Contract"]["Issuer"] == issuer
            and doc["Object"]["Contract"]["Subject"] == subject]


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


async def join_until(joiner: dict, carrier: dict, seconds: float, tier: str = "member"):
    """`user.join` on `joiner` through `carrier`, as the joiner node itself.

    It answers the membership when the call ends within `seconds`, and None
    when it still waits then: the client leaves, which ends the call on the
    node and keeps its request.
    """
    qs = f"user.join?node={carrier['identity']}&tier={tier}&out=json"
    async with await astral.connect(joiner["endpoint"], token=joiner["token"]) as c:
        try:
            return await asyncio.wait_for(jsonops.value(c, qs), seconds)
        except asyncio.TimeoutError:
            return None


async def answer_join(key: dict, user_token: str, joiner: str, answer: str = "approve",
                      window: float = ANSWER_WINDOW):
    """The User answers the open join request of `joiner` on `key`, the node
    that holds the User's key, and returns the answer the node wrote.

    It waits up to `window` seconds for a request it can answer.
    """
    deadline = time.monotonic() + window
    async with await astral.connect(key["endpoint"], token=user_token) as c:
        while True:
            for id_, status in await join_requests(c, joiner):
                if status != OPEN:
                    continue
                try:
                    return await jsonops.value(c, f"user.answer_request?id={id_}&answer={answer}&out=json")
                except jsonops.OpError as e:
                    if not any(text in str(e) for text in NOT_YET):
                        raise
            if time.monotonic() >= deadline:
                raise TimeoutError(f"{key['identity']} had no join request of {joiner} to {answer} within {window:.0f} s")
            await asyncio.sleep(POLL)


async def admit(key: dict, user_token: str, joiner: dict, seconds: float, tier: str = "member",
                carrier: dict | None = None):
    """`joiner` joins through `carrier` while the User answers on `key`; the
    membership the join answers.

    The carrier is `key` unless a member that does not hold the User's key
    carries the join: its request reaches `key` through the sync.

    why both calls end with this one: a join that failed has nothing for the
    answer to approve, and an answer that was refused leaves the join waiting
    for a membership that never comes. The call that is left would go on
    polling, and could approve the next request the joiner files.
    """
    join = asyncio.ensure_future(join_until(joiner, carrier or key, seconds, tier))
    answer = asyncio.ensure_future(answer_join(key, user_token, joiner["identity"], window=seconds))
    try:
        joined, _ = await asyncio.gather(join, answer)
    finally:
        join.cancel()
        answer.cancel()
        await asyncio.gather(join, answer, return_exceptions=True)
    if joined is None:
        raise TimeoutError(f"{joiner['identity']} did not join through {(carrier or key)['identity']} within {seconds:.0f} s")
    return joined
