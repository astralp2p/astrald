#!/usr/bin/env python3
"""Driver: three apps hold four objects, then the User purges the repo.

The User stores X, Y, Z and W, registers apps A, B and N, gives A and B
`mod.auth.store_objects_action` with a contract from the User to the app
(`store_permit`) and N nothing, and then:

- A and B hold X; A unholds X. Only B's hold should remain.
- A holds Y for EXPIRY. The hold should lapse before the purge.
- A holds Z indefinitely, then again for REHOLD. The indefinite hold should
  win the merge (`HoldObject` in `mod/apphost/src/db.go`).
- N tries to hold W and should be refused `not permitted`
  (`op_hold_object.go:36`).
- B unholds Z, which it never held. The node answers `ack` and A's hold on Z
  should stay.

The driver sleeps WAIT, lists each app's holds, and purges `local` as the
User. It records what it saw as facts, and `verify.py` checks the
repository and each app's holds itself.

The payloads are typed `astral.Query` records for the reason hold-purge's
README gives: purge frees only objects the objects module tracks, and an
untyped blob is never tracked. With raw bytes nothing would be purged, and a
broken hold would look the same as a working one.
"""
import asyncio
import datetime
import time

import astral
from astral.api.auth import Contract, Permit, SignedContract
from astral.errors import AstralError
from astral.object import Query
from astral.types import Identity, Time

from lib.sessionio import load, write_facts

STORE = "mod.auth.store_objects_action"
NOT_PERMITTED = "not permitted"

# why: the auth indexer follows node1's `local`, so a stored contract
# authorizes a moment after objects.store answers, not at once.
INDEX_WINDOW = 10.0
INDEX_POLL = 0.1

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


async def store_permit(u, endpoint: str, user: Identity, app) -> None:
    """The User, on the session `u`, gives `app` STORE: a contract from the
    User to the app that each party signs under its own key, stored in
    node1's `local`, where the auth indexer finds it.

    why no apphost.request_contract: StoreObjects is on the deny-list of
    astrald `mod/auth/requestable.go`, so the op refuses it at once with
    `action not requestable`.
    why each party signs its own side: auth.sign_contract signs as both
    parties, and it refuses the User the app's side (sign-contract-guard).
    crypto.sign_hash signs the contract's hash under the caller's own key.
    why it authorizes: node1 holds the keys of both parties, so it indexes
    the contract as node-local (astrald `admitToIndex` in `mod/user`), and
    the walk ends at the User, who holds StoreObjects at every chain link.
    """
    body = Contract(issuer=user, subject=app.identity,
                    permits=[Permit(action=STORE, constraints=None, delegation=0)],
                    expires_at=Time(Time.now() + 3600 * 10**9))
    digest = body.signable_hash()
    async with await astral.connect(endpoint, token=app.token) as a:
        subject_sig = await a.crypto.sign_hash(digest)
    signed = SignedContract(contract=body, issuer_sig=await u.crypto.sign_hash(digest),
                            subject_sig=subject_sig)
    await u.objects.store(signed, repo="local")


async def hold_when_permitted(app, object_id: str) -> None:
    """`app` holds `object_id`, asked again while node1 answers
    `not permitted`: the auth indexer has not indexed the app's contract yet.
    """
    deadline = time.monotonic() + INDEX_WINDOW
    while True:
        try:
            return await app.apphost.hold_object(object_id)
        except AstralError as e:
            if NOT_PERMITTED not in str(e) or time.monotonic() >= deadline:
                raise
        await asyncio.sleep(INDEX_POLL)


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    endpoint = n1["endpoint"]

    user = Identity.from_json(doc["facts"]["user_id"])

    async with await astral.connect(endpoint, token=doc["facts"]["user_token"]) as u:
        ids = [str(i) for i in await u.objects.store(
            *(Query(query_string=f"hold-isolation: object {n}") for n in "XYZW"),
            repo="local")]
        assert len(set(ids)) == 4, f"the four payloads collided: {ids}"
        X, Y, Z, W = ids
        tokens = {
            "A": await u.apphost.register(name="hold-isolation-a"),
            "B": await u.apphost.register(name="hold-isolation-b"),
            "N": await u.apphost.register(name="hold-isolation-n"),
        }
        for k in "AB":
            await store_permit(u, endpoint, user, tokens[k])

    apps = {k: {"identity": str(t.identity), "token": t.token} for k, t in tokens.items()}
    lists = {}

    async with await astral.connect(endpoint, token=apps["A"]["token"]) as a, \
            await astral.connect(endpoint, token=apps["B"]["token"]) as b, \
            await astral.connect(endpoint, token=apps["N"]["token"]) as n:
        await hold_when_permitted(a, X)
        await hold_when_permitted(b, X)
        await a.apphost.unhold_object(X)

        await a.apphost.hold_object(Y, duration=EXPIRY)

        await a.apphost.hold_object(Z)
        await a.apphost.hold_object(Z, duration=REHOLD)

        apps["N"]["hold_W"] = await attempt(n.apphost.hold_object(W))
        apps["B"]["unhold_Z"] = await attempt(b.apphost.unhold_object(Z))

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
        "apps": apps,
        "lists": lists,
        "purged": purged,
    })
    print(f"driver: N hold W -> {apps['N']['hold_W']!r}; "
          f"B unhold Z -> {apps['B']['unhold_Z']!r}; "
          f"A held {len(lists['A_before'])} then {len(lists['A'])}, "
          f"B {len(lists['B'])}; purge freed {len(purged)} object(s)")


asyncio.run(main())
