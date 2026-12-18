#!/usr/bin/env python3
"""Oracle: an unclaimed node registers an app only while register_auto_approve
is on, and with it off the node declines with its own reason.

The driver's record first: `autoapprove-on` answered a token, and
`autoapprove-off` refused with the node's own text. Then each node itself:

- the token authenticates as its app, and `autoapprove-on` lists it;
- `autoapprove-off` refuses a token-less registration again, with the same
  text, and lists no token more than before it;
- both nodes still read `fresh`: a registration claims nothing.
"""
import asyncio

import astral
from astral.errors import RemoteError

from lib.registration import register
from lib.sessionio import load

# The refusal of mod/apphost errUnclaimed: ErrRegistrationDeclined and the
# reason.
DECLINED = ("registration declined: this node is unclaimed and "
            "register_auto_approve is off")
NAME = "app-register-unclaimed"
DEADLINE = 30


async def check_on(node: dict, r: dict) -> None:
    assert not r["refused"], (
        f"autoapprove-on refused a registration: {r['error']} {r['text']!r}")
    async with await astral.connect(node["endpoint"], token=r["token"]) as a:
        who = str(await a.apphost.whoami())
    assert who == r["identity"], f"the token authenticates as {who}, not {r['identity']}"
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        listed = {str(t.identity) for t in await c.apphost.list_tokens()}
        state = (await c.user.info()).state
    assert r["identity"] in listed, f"autoapprove-on lists no token of {r['identity']}"
    assert state == "fresh", f"autoapprove-on reads {state} after a registration"


async def check_off(node: dict, r: dict) -> None:
    assert r["refused"] and r["error"] == "RemoteError" and r["text"] == DECLINED, (
        f"autoapprove-off answered {r}; want the node's {DECLINED!r}")

    # why again, by the oracle: the refusal must mint nothing
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        before = len(await c.apphost.list_tokens())
    async with await astral.connect(node["endpoint"]) as c:     # no token
        try:
            await register(c, NAME, timeout=DEADLINE)
        except RemoteError as e:
            text = e.message
        else:
            raise AssertionError("autoapprove-off answered the oracle's registration")
    assert text == DECLINED, f"autoapprove-off refused the oracle with {text!r}"
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        after = len(await c.apphost.list_tokens())
        state = (await c.user.info()).state
    assert after == before, f"a declined registration left {after - before} new token(s)"
    assert state == "fresh", f"autoapprove-off reads {state} after the refusals"


async def main():
    doc = load()
    nodes, f = doc["nodes"], doc["facts"]["register_unclaimed"]
    await check_on(nodes["autoapprove-on"], f["autoapprove-on"])
    await check_off(nodes["autoapprove-off"], f["autoapprove-off"])
    print("oracle: autoapprove-on registered an app, autoapprove-off declined "
          "with the switch named, and neither node was claimed")


asyncio.run(main())
