#!/usr/bin/env python3
"""Driver: the joiner calls user.join once more and collects its membership.

The User answered while `joiner` was down, and `carrier` holds the membership.
The call ends at once with it, and files nothing: the carrier hands over the
membership of the request it already holds.
"""
import asyncio
import sys

from lib import joinreq
from lib.sessionio import load

# why a deadline: the call asks for no answer, so it ends in seconds; a call
# that waits instead found no membership.
DEADLINE = 30


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["join_pending"]
    request = doc["facts"]["join_joiner_restart"]["request"]

    joined = await joinreq.join_until(nodes["joiner"], nodes["carrier"], DEADLINE)
    if joined is None:
        sys.exit(f"driver: user.join did not end within {DEADLINE} s, although the User answered")
    contract = joined["Contract"]
    for want, got, what in ((f["joiner"], contract["Subject"], "subject"),
                            (f["user"], contract["Issuer"], "issuer"),
                            (request, contract["RequestID"], "request")):
        if got != want:
            sys.exit(f"driver: the membership names {got} as its {what}; want {want}")

    print(f"driver: joiner called user.join again and got the membership of {request}")


asyncio.run(main())
