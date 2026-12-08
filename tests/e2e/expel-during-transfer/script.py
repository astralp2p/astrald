#!/usr/bin/env python3
"""Driver: the User bans node2 while node2 is reading a large object from node1.

0. The driver claims node1 for a software User key, as
   bootstrap-user-software-key does. node1 and node2 learn each other's
   endpoint, and the User links node2 and adopts it at the Trusted tier, as
   adopt-node does at the default tier.
1. The User stores a large object on node1, in its `local` repository.
2. node2, a swarm member with its own token, opens a streaming read of it
   from node1 and takes the first megabyte at a throttled pace.
3. The User expels node2 on node1, with the read still open.
4. node2 keeps reading at the same pace until the stream ends, breaks or
   stalls. What happened is the `transfer` fact: recorded for the report,
   never judged. The docs do not say whether a stream authorized before the
   ban may finish.

The oracle judges the ban and a fresh read by its own calls.

why Trusted: node1 shows its objects to Trusted and Privileged siblings, and a
Member reads none (astrald, the tier matrix). The ban, not the tier, must be
what ends node2's reads.
why the driver claims node1 itself: user.accept_membership refuses a node that
is already claimed, so a node2 adopt-node made a Member cannot become Trusted.
Without an `after`, the test is a root destroyer, which the planner runs only
on a fresh world.
why a raw adopt query: the astral-py `user.adopt` wrapper this suite pins
sends no `tier` argument.
"""
import asyncio
import hashlib
import time

import astral
from astral import querystring
from astral.api.crypto import public_key_to_identity

from lib.claim import new_claim_contract
from lib.sessionio import load, write_facts

SIZE = 32 * 1024 * 1024    # large enough that the link cannot buffer it whole
CHUNK = 256 * 1024
PACE = 0.05                # s between chunks: ~5 MB/s, a 6 s transfer
BEFORE = 1024 * 1024       # bytes read before the ban
STALL = 20.0               # one read may wait this long before the stream counts as stalled
BUDGET = 90.0              # the whole transfer, after the ban


async def bootstrap_user(n1: dict) -> tuple[str, str]:
    """A software User key on node1, its claim, and a User token
    (bootstrap-user-software-key's steps)."""
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        entropy = await c.bip137sig.new_entropy(bits=256)
        mnemonic = await c.bip137sig.mnemonic(entropy)
        seed = await c.bip137sig.seed(mnemonic)
        privkey = await c.bip137sig.derive_key(seed, path="m/1791'/0'/0'/0/0")
        await c.objects.store(privkey)
        user_id = str(public_key_to_identity(await c.crypto.public_key(privkey)))
        contract = await new_claim_contract(c, user=user_id)
        await c.user.accept_contract(await c.auth.sign_contract(contract))
        access = await c.apphost.create_token(user_id)
    return user_id, access.token


async def adopt_trusted(n1: dict, n2: dict, user_token: str) -> None:
    """Link node2 to node1 and adopt it at the Trusted tier (adopt-node's steps)."""
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        await c.nodes.add_endpoint(n2["identity"], n2["lan_endpoint"], experimental=True)
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        await c.nodes.add_endpoint(n1["identity"], n1["lan_endpoint"], experimental=True)
    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        await c.nodes.new_link(n2["identity"], endpoint=n2["lan_endpoint"],
                               strategies="basic", experimental=True, timeout=60.0)
        await c.call_one(querystring.build(
            "user.adopt", {"identity": n2["identity"], "tier": "trusted"}))


def block(i: int) -> bytes:
    return hashlib.sha256(b"expel-during-transfer %d" % i).digest() * (CHUNK // 32)


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]

    user_id, user_token = await bootstrap_user(n1)
    await adopt_trusted(n1, n2, user_token)

    async with await astral.connect(n1["endpoint"], token=user_token) as c:
        async with c.objects.create(repo="local") as w:
            for i in range(SIZE // CHUNK):
                await w.write(block(i))
            object_id = str(await w.commit())

    got = 0
    transfer = {"size": SIZE, "ended": None}
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c2:
        async with c2.objects.open_read(object_id, target=n1["identity"]) as s:
            while got < BEFORE:
                data = await s.read_bytes(CHUNK, timeout=STALL)
                assert data, f"the stream ended after {got} B, before the ban"
                got += len(data)
                await asyncio.sleep(PACE)
            transfer["before_ban"] = got

            async with await astral.connect(n1["endpoint"],
                                            token=user_token) as c:
                signed = await c.user.expel(n2["identity"])
            expelled = str(signed.expulsion.subject)
            t0 = time.monotonic()

            while time.monotonic() - t0 < BUDGET:
                try:
                    data = await s.read_bytes(CHUNK, timeout=STALL)
                except Exception as e:  # noqa: BLE001 — a cut stream is the finding
                    transfer["ended"] = f"error: {type(e).__name__}: {e}"
                    break
                if not data:
                    transfer["ended"] = "eof"
                    break
                got += len(data)
                await asyncio.sleep(PACE)
            else:
                transfer["ended"] = "budget"
            transfer["after_ban_s"] = round(time.monotonic() - t0, 1)

    transfer["received"] = got
    transfer["complete"] = got == SIZE
    write_facts({"user_id": user_id, "user_token": user_token,
                 "expelled_id": expelled, "object_id": object_id,
                 "transfer": transfer})
    print(f"driver: node2 {expelled[:16]}… expelled after {transfer['before_ban']} "
          f"of {SIZE} B; stream ended {transfer['ended']} with {got} B")


asyncio.run(main())
