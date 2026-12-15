#!/usr/bin/env python3
"""While joiner is stopped: the User answers its request on key.

`key` holds the User's key, and the request, the proposal and the joiner's
signature are in its set, so the answer completes the membership without
`joiner`. The script waits until `carrier` lists the request fulfilled, so the
membership is on a member before `joiner` comes back.
"""
import asyncio
import time

import astral

from lib import joinreq
from lib.sessionio import load

DELIVER = 60.0     # how long the membership may take to reach carrier
POLL = 0.5


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    carrier = nodes["carrier"]

    answer = await joinreq.answer_join(nodes["key"], f["user_token"], f["joiner"], as_="user")
    assert answer["Signer"] == f["user"], (
        f"the answer was signed by {answer['Signer']}; want the User {f['user']}")

    async with await astral.connect(carrier["endpoint"], token=carrier["token"]) as c:
        deadline = time.monotonic() + DELIVER
        while [s for _, s in await joinreq.join_requests(c, f["joiner"])] != [joinreq.FULFILLED]:
            assert time.monotonic() < deadline, (
                f"carrier did not list the request fulfilled within {DELIVER:.0f} s")
            await asyncio.sleep(POLL)
    print("while_down: the User answered the request of joiner on key while joiner "
          "was down; carrier lists it fulfilled")


asyncio.run(main())
