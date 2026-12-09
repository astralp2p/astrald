#!/usr/bin/env python3
"""Driver: record the open request of the joiner before the carrier restarts.

The harness restarts `carrier` after this driver (test.toml `restart`). The
driver reads the one open join request of `joiner` on `carrier` and how many
times `carrier` has restarted so far.
"""
import asyncio
import sys

import astral

from lib import joinreq
from lib.sessionio import load, write_facts


async def main():
    doc = load()
    carrier, f = doc["nodes"]["carrier"], doc["facts"]["join_pending"]
    async with await astral.connect(carrier["endpoint"], token=carrier["token"]) as c:
        requests = await joinreq.join_requests(c, f["joiner"])
    if len(requests) != 1 or requests[0][1] != joinreq.OPEN:
        sys.exit(f"driver: carrier lists {requests}; want one open join request of joiner")

    write_facts({"join_carrier_restart": {
        "request": requests[0][0], "restarts_before": carrier.get("restarts") or 0}})
    print(f"driver: carrier holds the open request {requests[0][0]} of joiner")


asyncio.run(main())
