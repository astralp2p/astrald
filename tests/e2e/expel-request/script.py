#!/usr/bin/env python3
"""Driver: node2, a member, files a request to expel node3, and the User
approves it on node1, while node1, node2 and node3 run in the User's swarm.

node2's `user.file_expel_request` files the request in node2's SwarmState
and waits for its outcome. node1 pulls the request, and the User's
`user.answer_request` on node1, as=user, signs the Expulsion that names it. node2's
call ends with that Expulsion once node2 pulls it. The oracle judges by its
own reads.

why jsonops: astral-py has no client for `user.file_expel_request`,
`user.swarm_requests` or `user.answer_request`.
"""
import asyncio
import time
from urllib.parse import urlencode

import astral

from lib import jsonops
from lib.sessionio import load, write_facts
from lib.swarmstate import expel_requests

PULL = 30.0      # node1 pulls an entry of a linked member as it is added
OUTCOME = 30.0   # node2 pulls the Expulsion node1 adds, then its call ends
POLL = 0.5


async def open_request(c, filer: str, subject: str) -> str:
    """The entry ID of the open request filer filed to expel subject, once
    the SwarmState of the node `c` is connected to holds it."""
    deadline = time.monotonic() + PULL
    while True:
        for id_, (status, r) in (await expel_requests(c)).items():
            if (status == "open" and r["FiledBy"] == filer
                    and r["Subject"] == subject):
                return id_
        assert time.monotonic() < deadline, (
            "node1's SwarmState holds no open request of node2 to expel "
            f"node3 within {PULL:.0f} s")
        await asyncio.sleep(POLL)


async def main():
    doc = load()
    n1, n2, n3 = (doc["nodes"][n] for n in ("node1", "node2", "node3"))
    user_token = doc["facts"]["user_token"]
    file_qs = "user.file_expel_request?" + urlencode(
        {"identity": n3["identity"], "out": "json"})

    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c2:
        filing = asyncio.create_task(jsonops.call(c2, file_qs))
        async with await astral.connect(n1["endpoint"],
                                        token=user_token) as c1:
            request_id = await open_request(c1, n2["identity"],
                                            n3["identity"])
            # why as=user: the User's key signs an Expulsion, and the
            # caller names it, as control-plane does (astrald c7_migration).
            approved = await jsonops.value(c1, "user.answer_request?" +
                                           urlencode({"id": request_id,
                                                      "answer": "approve",
                                                      "as": "user",
                                                      "out": "json"}))
        filed = await asyncio.wait_for(filing, OUTCOME)

    write_facts({"expel_request": {"request_id": request_id,
                                   "approved": approved, "filed": filed}})
    print(f"driver: node2 filed {request_id[:16]}… to expel node3, the User "
          "approved it on node1, and node2's call ended")


asyncio.run(main())
