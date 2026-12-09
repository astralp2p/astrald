#!/usr/bin/env python3
"""Oracle: a member's request to expel node3 ends with the User's ban that
names it, and the ban lives in SwarmState.

- node2's `user.file_expel_request` answered the request's entry ID first,
  and ended with the User's Expulsion of node3 naming that request as
  `RequestID`, then eos (`mod/user/src/op_file_expel_request.go`);
- the User's `user.answer_request` on node1 answered the same Expulsion
  (`mod/user/src/answer_expel.go`);
- node1's `user.swarm_requests` lists the request, filed by node2 to expel
  node3, as `fulfilled`;
- node1's and node2's SwarmState hold that Expulsion, read with node1's User
  token and node2's own token;
- node3 reads itself `unclaimed` within LEAVE seconds, and its log holds the
  leave (`mod/user/src/expel.go`, leaveSwarm): node1 was linked with node3,
  so its store's hook pushed the ban to node3.
"""
import asyncio
import time

import astral

from lib import nodefs
from lib.sessionio import load
from lib.swarmstate import EXPULSION, expel_requests, expulsions

LEAVE = 30.0       # node1's hook brings node3 its ban over a new link
POLL = 0.5
LEFT = "leaving the swarm: this node is expelled"


async def bans_named(node: dict, token: str, request_id: str) -> list:
    """The expulsions in node's SwarmState that name request_id."""
    async with await astral.connect(node["endpoint"], token=token) as c:
        return [e for e in (await expulsions(c)).values()
                if e["RequestID"] == request_id]


async def node_state(c) -> str:
    """node3's state as node3 reads it, `leaving` while it cannot say.

    why: between storing the ban and clearing its contract, node3 is still
    claimed but no longer a member, so user.info answers its own token "not
    permitted" (expel-propagation, Also observed).
    """
    try:
        return (await c.user.info()).state
    except astral.errors.RemoteError as e:
        if e.message != "not permitted":
            raise
        return "leaving"


async def until_left(node: dict) -> str:
    """node3's state once it left the swarm, or at the deadline."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        deadline = time.monotonic() + LEAVE
        state = await node_state(c)
        while state in ("claimed", "leaving") and time.monotonic() < deadline:
            await asyncio.sleep(POLL)
            state = await node_state(c)
    return state


def check_stream(filed: list, request_id: str) -> dict:
    """The Expulsion node2's call ended with, once the stream checks out."""
    types = [d["Type"] for d in filed]
    assert "error_message" not in types, (
        f"node2's user.file_expel_request answered an error: {filed}")
    assert filed[0]["Object"] == request_id, (
        f"node2's call answered {filed[0]} first; want the entry ID "
        f"{request_id}")
    assert types[-2:] == [EXPULSION, "eos"], (
        f"node2's call ended with {types[-2:]}; want the Expulsion and eos")
    return filed[-2]["Object"]["Expulsion"]


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    facts = doc["facts"]
    user_id, user_token = facts["user_id"], facts["user_token"]
    request_id = facts["expel_request"]["request_id"]

    ban = check_stream(facts["expel_request"]["filed"], request_id)
    want = {"Issuer": user_id, "Subject": n3["identity"],
            "RequestID": request_id}
    assert {k: ban[k] for k in want} == want, (
        f"node2's call ended with the ban {ban}; want {want}")
    assert facts["expel_request"]["approved"]["Expulsion"] == ban, (
        "node1's user.answer_request answered "
        f"{facts['expel_request']['approved']}, not the ban {ban}")

    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        listed = (await expel_requests(c)).get(request_id)
    assert listed is not None, (
        f"node1's user.swarm_requests does not list {request_id}")
    status, r = listed
    assert (status, r["FiledBy"], r["Subject"]) == (
        "fulfilled", n2["identity"], n3["identity"]), (
        f"node1 lists {request_id} as {status}, filed by {r['FiledBy']} to "
        f"expel {r['Subject']}; want fulfilled, node2 to expel node3")

    for name, node, token in (("node1", n1, user_token),
                              ("node2", n2, n2["token"])):
        held = await bans_named(node, token, request_id)
        assert held == [ban], (
            f"{name}'s SwarmState holds {held} naming {request_id}; want the "
            "one ban node2's call ended with")

    state = await until_left(n3)
    assert state == "unclaimed", (
        f"node3 reads itself {state!r} {LEAVE:.0f} s after the oracle's "
        "start; want unclaimed: it never learned its ban")
    assert LEFT in nodefs.log(n3), (
        f"node3's log holds no {LEFT!r}: leaveSwarm never ran")
    print(f"oracle: node2's request {request_id[:16]}… ended with the User's "
          "ban of node3, node1 and node2 hold it, and node3 left the swarm")


asyncio.run(main())
