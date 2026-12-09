#!/usr/bin/env python3
"""While node3 is stopped: node1 files a request to expel a throwaway
identity.

node1's `user.file_expel_request` adds the request to node1's SwarmState and
waits for an answer that never comes, so the script ends the call once node1
holds the request. The request stays in the set, open, for node3 to find when
it comes back.

why jsonops: astral-py has no client for `user.file_expel_request`.
"""
import asyncio
import time
from urllib.parse import urlencode

import astral

from lib import jsonops
from lib.sessionio import load
from lib.swarmstate import filed_expel_requests

FILED = 30.0
POLL = 0.5


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    subject = doc["facts"]["swarm_state_sync"]["subject"]
    file_qs = "user.file_expel_request?" + urlencode(
        {"identity": subject, "out": "json"})

    # why node1's own token: the op admits the node or its manager.
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        filing = asyncio.create_task(jsonops.call(c, file_qs))
        try:
            deadline = time.monotonic() + FILED
            while not (held := await filed_expel_requests(
                    c, n1["identity"], subject)):
                assert not filing.done(), (
                    f"node1's user.file_expel_request ended early: "
                    f"{filing.result()}")
                assert time.monotonic() < deadline, (
                    "node1's SwarmState holds no request of node1 to expel "
                    f"{subject} within {FILED:.0f} s")
                await asyncio.sleep(POLL)
        finally:
            filing.cancel()
            await asyncio.gather(filing, return_exceptions=True)
    (entry,) = held
    print(f"while_down: node1 filed {entry[:16]}… to expel {subject[:16]}… "
          "while node3 was down")


asyncio.run(main())
