#!/usr/bin/env python3
"""Driver: the joiner calls user.join again through the restarted carrier.

The call finds the request the first call left, since the carrier loaded it
from its own VFS, and waits for the User; the client leaves after DROP
seconds. The harness then stops `joiner`, `while_down.py` has the User answer,
and `joiner` starts again. The driver records the request and the number of
times `joiner` has restarted.
"""
import asyncio
import sys

import astral

from lib import joinreq
from lib.sessionio import load, write_facts

# why a drop this long: see join-pending-setup; the carrier finds the request
# and the joiner's signature in the set and files nothing.
DROP = 8


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    carrier, joiner = nodes["carrier"], nodes["joiner"]

    if await joinreq.join_until(joiner, carrier, DROP) is not None:
        sys.exit("driver: joiner joined although nobody answered its request")
    async with await astral.connect(carrier["endpoint"], token=carrier["token"]) as c:
        requests = await joinreq.join_requests(c, f["joiner"])
    recorded = doc["facts"]["join_carrier_restart"]["request"]
    if requests != [(recorded, joinreq.OPEN)]:
        sys.exit(f"driver: carrier lists {requests} after the second call; want only {recorded}, open")

    write_facts({"join_joiner_restart": {
        "request": recorded, "restarts_before": joiner.get("restarts") or 0}})
    print(f"driver: joiner called user.join again through the restarted carrier "
          f"and left; carrier still lists only {recorded}")


asyncio.run(main())
