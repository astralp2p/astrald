#!/usr/bin/env python3
"""Oracle: the app decided, and node1 went back to its default when it was removed.

The driver's apps hold no clause for `mod.nodes.see_links_action`, which
`nodes.links` asks of its caller, so the default answer is `not permitted`
(round 1, the control: no authority was asked and both apps were refused).

Round 2: the authority was asked about each app, once, by node1 itself, and
node1 did what it answered: `probe` got the links and `other` was refused.
Round 3: the authority answered no to the app it had allowed, and node1
refused that app. A refusal is only the authority's when it was asked, so each
round also counts the questions. Round 4: the authorizer was removed, the
authority was asked nothing more, and both apps read the default again.

Then node1 itself, read here: no assignment of the action is listed, and
each app, called again with the authority gone, is refused.
"""
import asyncio

import astral
from astral.errors import AstralError

from lib.sessionio import load

DEFAULT = "not permitted"


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    f = doc["facts"]["authorizer_answers"]
    steps, questions = f["steps"], f["questions"]
    assert list(steps) == ["no authorizer", "probe allowed", "no one allowed", "removed"], (
        f"rounds ran: {list(steps)}")

    def refused(r: dict, round_: str, who: str):
        assert not r["allowed"] and DEFAULT in r["detail"], (
            f"{round_}: {who} got {r['detail']!r}, want a refusal of {DEFAULT!r}")

    # 1. the control: the default answer, no authority asked
    s = steps["no authorizer"]
    refused(s["probe"], "no authorizer", "probe")
    refused(s["other"], "no authorizer", "other")
    assert s["asked"] == 0, f"no authorizer: the authority was asked {s['asked']} time(s)"

    # 2. the authority allowed one app and refused the other
    assert f["assigned"] == [[f["action"], f"astral://{f['apps']['authority']}:{f['op']}"]], (
        f"auth.list_authorizers listed {f['assigned']} after the set")
    s = steps["probe allowed"]
    assert s["probe"]["allowed"], (
        f"probe allowed: the authority answered ack for probe and node1 answered {s['probe']['detail']!r}")
    refused(s["other"], "probe allowed", "other")
    assert s["asked"] == 2, f"probe allowed: the authority was asked {s['asked']} time(s), want 2"
    assert [(q["about"], q["allow"]) for q in questions[:2]] == [(["probe"], True), (["other"], False)], (
        f"probe allowed: the authority was asked {questions[:2]}")

    # 3. the same app, refused when the authority says no
    s = steps["no one allowed"]
    refused(s["probe"], "no one allowed", "probe")
    refused(s["other"], "no one allowed", "other")
    assert s["asked"] == 4, f"no one allowed: the authority was asked {s['asked']} time(s), want 4"
    assert [(q["about"], q["allow"]) for q in questions[2:4]] == [(["probe"], False), (["other"], False)], (
        f"no one allowed: the authority was asked {questions[2:4]}")

    for q in questions:
        assert q["type"] == f["action"] and q["asked_by"] == f["node"], (
            f"a question was {q['type']} from {q['asked_by']}, want {f['action']} from node1")

    # 4. removed: the default again, and nobody asked
    s = steps["removed"]
    refused(s["probe"], "removed", "probe")
    refused(s["other"], "removed", "other")
    assert s["asked"] == 4, (
        f"removed: the authority was asked {s['asked'] - 4} more time(s) after auth.remove_authorizer")
    assert f["action"] not in f["listed_after_removal"], (
        f"auth.list_authorizers still lists {f['action']} after the removal")

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node:
        assert f["action"] not in [str(a.action) for a in await node.auth.list_authorizers()], (
            f"node1 lists an authorizer for {f['action']}")
    for who in ("probe", "other"):
        async with await astral.connect(n1["endpoint"], token=f["tokens"][who]) as c:
            try:
                await c.nodes.links(experimental=True, timeout=15)
            except AstralError as e:
                assert DEFAULT in str(e), f"{who} called again: {e}"
            else:
                raise AssertionError(f"{who} reads node1's links with no authorizer assigned")

    print("oracle: node1 allowed the app the authority answered ack for, refused the apps it "
          "answered no for, asked nothing after the removal and read the default again")


asyncio.run(main())
