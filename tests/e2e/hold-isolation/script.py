#!/usr/bin/env python3
"""Driver: three holders hold four objects, then the User purges the repo.

The User stores X, Y, Z and W and registers an app N. The holders are A, the
User, and B, node1's own token: both hold `mod.apphost.hold_object_action` on
node1, and an app holds it on no node. Then:

- A and B hold X; A unholds X. Only B's hold should remain.
- A holds Y for EXPIRY. The hold should lapse before the purge.
- A holds Z indefinitely, then again for REHOLD. The indefinite hold should
  win the merge (`HoldObject` in `mod/apphost/src/db.go`).
- N tries to hold W and should be refused `not permitted`: an app keeps its
  data in its own VFS, not in held objects.
- B unholds Z, which it never held. The node answers `ack` and A's hold on Z
  should stay.

The driver sleeps WAIT, lists each holder's holds, and purges `local` as the
User. It records what it saw as facts, and `verify.py` checks the
repository and each holder's holds itself.

The payloads are typed `astral.Query` records for the reason hold-purge's
README gives: purge frees only objects the objects module tracks, and an
untyped blob is never tracked. With raw bytes nothing would be purged, and a
broken hold would look the same as a working one.
"""
import asyncio
import datetime

import astral
from astral.errors import AstralError
from astral.object import Query

from lib.sessionio import load, write_facts

# why: an expiry the purge must outlive, and a re-hold shorter than it. The
# live run used 2 s / 1 s / 3 s. WAIT counts from after Z's re-hold, so Y has
# been held at least WAIT when the purge runs. The 1 s margin is wide on a
# local or Docker node, where an op on the open connections takes
# milliseconds. If a run flakes, widen WAIT rather than drop an assertion.
EXPIRY = datetime.timedelta(seconds=2)
REHOLD = datetime.timedelta(seconds=1)
WAIT = 3


async def attempt(coro) -> str:
    """`ack` when the op answered ack, else the error text the node sent."""
    try:
        await coro
        return "ack"
    except AstralError as e:
        return str(e)


async def held(app) -> list[str]:
    return sorted(str(i) for i in await app.apphost.list_held_objects())


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    endpoint = n1["endpoint"]

    async with await astral.connect(endpoint, token=doc["facts"]["user_token"]) as u:
        ids = [str(i) for i in await u.objects.store(
            *(Query(query_string=f"hold-isolation: object {n}") for n in "XYZW"),
            repo="local")]
        assert len(set(ids)) == 4, f"the four payloads collided: {ids}"
        X, Y, Z, W = ids
        app = await u.apphost.register(name="hold-isolation-n")

    holders = {"A": {"token": doc["facts"]["user_token"]},
               "B": {"token": n1["token"]},
               "N": {"identity": str(app.identity), "token": app.token}}
    lists = {}

    async with await astral.connect(endpoint, token=holders["A"]["token"]) as a, \
            await astral.connect(endpoint, token=holders["B"]["token"]) as b, \
            await astral.connect(endpoint, token=holders["N"]["token"]) as n:
        await a.apphost.hold_object(X)
        await b.apphost.hold_object(X)
        await a.apphost.unhold_object(X)

        await a.apphost.hold_object(Y, duration=EXPIRY)

        await a.apphost.hold_object(Z)
        await a.apphost.hold_object(Z, duration=REHOLD)

        holders["N"]["hold_W"] = await attempt(n.apphost.hold_object(W))
        holders["B"]["unhold_Z"] = await attempt(b.apphost.unhold_object(Z))

        # Taken before any hold can lapse, so Y missing later means it
        # expired, not that it was never held.
        lists["A_before"] = await held(a)

        await asyncio.sleep(WAIT)

        lists["A"] = await held(a)
        lists["B"] = await held(b)
        lists["N"] = await held(n)

    async with await astral.connect(endpoint, token=doc["facts"]["user_token"]) as u:
        purged = [str(i) for i in await u.objects.purge("local")]

    write_facts({
        "ids": dict(zip("XYZW", ids)),
        "holders": holders,
        "lists": lists,
        "purged": purged,
    })
    print(f"driver: N hold W -> {holders['N']['hold_W']!r}; "
          f"B unhold Z -> {holders['B']['unhold_Z']!r}; "
          f"A held {len(lists['A_before'])} then {len(lists['A'])}, "
          f"B {len(lists['B'])}; purge freed {len(purged)} object(s)")


asyncio.run(main())
