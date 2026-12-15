#!/usr/bin/env python3
"""Oracle: the app heard each outcome once, and every member holds the same
results.

The runner restarts ar2 between driver and oracle (test.toml `restart`). The
app is the process the driver started (lib/apps.py), still running. Claims:

- the harness restarted ar2 once, and the app process is the same one;
- the answers: the User's approval of request 1 and ar1's node approval of
  request 2 were written; ar2's node approval of request 3 answered
  `no power`; the User's decline of request 4 was written;
- request 1 ended `approved` on the app's stream, which acked it, so no
  callback delivered it;
- request 2 reached the app by callback once, `approved`, with ar2's result
  and the Approval it names;
- request 3 reached the app by callback once, `expired`, with no result;
- request 4: the app refused its deliveries before the restart, and after ar2
  registered the handler again one delivery, `declined`, with ar2's result
  and the Decline, was acked;
- every callback came from ar2, and none followed an ack, QUIET seconds on;
- ar1 and ar2 hold the same results of the app's requests: ar2's, approved
  for 1 and 2 and declined for 4, and none for request 3.
"""
import asyncio
import time

import astral

from lib import apps, swarmstate
from lib.sessionio import load

NAME = "app-request-approval-app"
RESULT = "mod.apphost.signed_custom_request_result"
NO_POWER = "no power"
# why 90 s: after the restart the app's registrar binds again on its own
# backoff, and the courier calls at the registration or on its own backoff
REDELIVERY = 90.0
QUIET = 30.0      # step 5: no delivery after an ack
CONVERGE = 30.0   # ar1 pulls ar2's results by the sync
POLL = 0.5


def deliveries(s: dict, step: str) -> list:
    return [d for d in s.get("deliveries", []) if d["step"] == step]


def check_once(s: dict, step: str, outcome: str, ar2: str, verdict: str = "",
               answer: str = "") -> dict:
    """The one acked delivery of `step`, which is its last delivery."""
    ds = deliveries(s, step)
    acked = [d for d in ds if d["acked"]]
    assert len(acked) == 1, (
        f"request {step} has {len(acked)} acked deliveries of {len(ds)}; want one")
    d = acked[0]
    assert ds[-1] is d, f"request {step} was delivered after its ack: {ds[ds.index(d) + 1:]}"
    assert d["outcome"] == outcome, f"request {step} was delivered {d['outcome']}; want {outcome}"
    assert d["caller"] == ar2, f"request {step} was delivered by {d['caller']}; want ar2 {ar2}"
    if verdict:
        assert d.get("result_host") == ar2 and d.get("verdict") == verdict, (
            f"request {step} carried the result of {d.get('result_host')} with "
            f"{d.get('verdict')}; want ar2's, {verdict}")
        assert d.get("answer") == answer, (
            f"request {step} carried the answer {d.get('answer')}; want {answer}")
    else:
        assert not d.get("result_host") and not d.get("answer"), (
            f"request {step} carried a result or an answer: {d}")
    return d


async def results(node: dict, requests: dict) -> dict:
    """The results node holds of the app's requests: request ID -> result."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        entries = await swarmstate.entries(c)
    ids = set(requests.values())
    return {d["Object"]["CustomRequestResult"]["RequestID"]: d["Object"]["CustomRequestResult"]
            for d in entries.values()
            if d["Type"] == RESULT and d["Object"]["CustomRequestResult"]["RequestID"] in ids}


async def main():
    doc = load()
    f = doc["facts"]["app_request_approval"]
    ar1, ar2 = doc["nodes"]["ar1"], doc["nodes"]["ar2"]
    app = apps.get(NAME)
    try:
        restarts = (ar2.get("restarts") or 0) - f["ar2_restarts_before"]
        assert restarts == 1, f"ar2 was restarted {restarts} times between driver and oracle, not once"
        assert app.pid == f["pid"] and app.alive(), (
            f"the app process (pid {f['pid']}) is gone:\n{app.log_tail()}")

        for key in ("approve_1", "approve_2", "decline_4"):
            assert not f[key]["refused"], f"{key} was refused: {f[key].get('detail')}"
        assert f["approve_3"]["refused"] and f["approve_3"]["detail"] == NO_POWER, (
            f"ar2's node approval of request 3 answered {f['approve_3']}; want {NO_POWER!r}")

        app.wait_state(lambda s: any(d["acked"] for d in deliveries(s, "4")), timeout=REDELIVERY)
        time.sleep(QUIET)
        s = app.state()
        assert s["pid"] == f["pid"], "the app's state is from another process"
        assert not s.get("errors"), f"the app saw errors: {s['errors']}"
        assert not deliveries(s, "?"), f"the app was called with requests it did not file: {deliveries(s, '?')}"

        r1 = s["requests"]["1"]
        assert r1.get("outcome") == "approved" and r1.get("answers", 0) >= 1, (
            f"request 1 ended {r1} on its stream; want approved after the User's Approval")
        assert not deliveries(s, "1"), (
            f"request 1, acked on its stream, was delivered by callback: {deliveries(s, '1')}")
        check_once(s, "2", "approved", f["ar2"], "approved", "mod.user.signed_approval")
        check_once(s, "3", "expired", f["ar2"])
        d4 = check_once(s, "4", "declined", f["ar2"], "declined", "mod.user.signed_decline")
        filed = s["requests"]["4"]["filed_attach"]
        refused = [d for d in deliveries(s, "4") if not d["acked"]]
        assert refused and all(d["attach"] <= filed for d in refused), (
            f"request 4's refused deliveries {refused}; want at least one before the restart")
        assert d4["attach"] > filed, (
            f"request 4 was acked under attach {d4['attach']}; want one after the restart (> {filed})")

        want = {f["requests"]["1"]: "approved", f["requests"]["2"]: "approved",
                f["requests"]["4"]: "declined"}
        deadline = time.monotonic() + CONVERGE
        while True:
            held = {name: await results(node, f["requests"]) for name, node in (("ar1", ar1), ("ar2", ar2))}
            if held["ar1"].keys() == held["ar2"].keys() == want.keys() or time.monotonic() >= deadline:
                break
            await asyncio.sleep(POLL)
        for name, rs in held.items():
            got = {rid: r["Verdict"] for rid, r in rs.items()}
            assert got == want, f"{name} holds the results {got}; want {want}, none for request 3"
            hosts = {r["Host"] for r in rs.values()}
            assert hosts == {f["ar2"]}, f"{name} holds results by {hosts}; want ar2's alone"

        print(f"oracle: ar2 restarted once; the app (pid {f['pid']}) heard request 1 approved on "
              f"its stream, 2 approved and 3 expired by callback, and 4 declined by callback "
              f"after the restart ({len(refused)} refused before), each once; ar1 and ar2 hold "
              f"the same three results")
    finally:
        app.stop()


asyncio.run(main())
