#!/usr/bin/env python3
"""Driver: an app answers node1's question whether another app may act.

`auth.set_authorizer` assigns an external authority to an action type. node1
asks it last, after its modules and the contract chain, whenever it authorizes
that action for the direct caller (`mod/auth/src/authorize.go`). With an
`astral://<identity>:<op>` endpoint the authority is an app: node1 sends it the
action as a query, and only an `ack` back allows
(`mod/auth/src/external_astral_authorizer.go`).

The driver acts and judges nothing. It registers three apps on node1 as the
User: the authority, `probe` and `other`. The probes hold no clause for the
action. `nodes.links` asks `mod.nodes.see_links_action` of its caller, which
only the node, the User and a swarm manager pass. The authority serves OP, logs
every question it gets and answers `ack` for the actors POLICY allows and an
identity, which is no ack, for the rest.

In four rounds both apps call `nodes.links` with their own tokens:

1. no assignment, so nothing is asked;
2. node1's token sets the authorizer, and POLICY allows `probe` alone;
3. POLICY allows no one;
4. POLICY allows `probe` again, and node1's token removes the authorizer
   first: a node that kept the authorizer would allow `probe` here.

Each round records what each app got and how many questions the authority had
been asked when it ended. The oracle judges them.
"""
import asyncio

import astral
from astral.errors import AstralError
from astral.object import Ack

from lib.sessionio import load, write_facts

# why this action: nodes.links asks it of its caller and nothing else on a
# one-node world does, and no handler passes an app that holds no clause for it.
ACTION = "mod.nodes.see_links_action"
OP = "test.authorizer_answers.decide"
# why 5 s: the default bound of one question is 250 ms, and the question goes
# through a test-host listener.
TIMEOUT = "5s"
DEADLINE = 15


async def links(endpoint: str, token: str) -> dict:
    """One `nodes.links` call as the app that holds `token`."""
    async with await astral.connect(endpoint, token=token) as c:
        try:
            got = await c.nodes.links(experimental=True, timeout=DEADLINE)
        except AstralError as e:
            return {"allowed": False, "detail": f"{type(e).__name__}: {e}"}
    return {"allowed": True, "detail": f"{len(got)} links"}


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    facts = doc["facts"]
    endpoint = n1["endpoint"]

    async with await astral.connect(endpoint, token=facts["user_token"]) as u:
        apps = {name: await u.apphost.register(name=f"authorizer-answers-{name}")
                for name in ("authority", "probe", "other")}
    ids = {name: str(a.identity) for name, a in apps.items()}
    tokens = {name: str(a.token) for name, a in apps.items()}

    policy: set[str] = set()      # the names of the apps the authority allows
    questions: list[dict] = []

    async def decide(q):
        """Log the question; answer ack for an app POLICY allows."""
        async with await q.accept(allow_unparsed=True) as stream:
            action = await stream.first(timeout=DEADLINE)
            payload = getattr(action, "payload", b"")
            about = [name for name in ("probe", "other") if bytes.fromhex(ids[name]) in payload]
            allow = bool(about) and about[0] in policy
            questions.append({"type": action.ASTRAL_TYPE, "about": about,
                              "asked_by": str(q.caller), "allow": allow})
            await stream.send(Ack() if allow else apps["authority"].identity)
            await stream.send_eos()

    steps = {}

    async def step(name: str):
        steps[name] = {"probe": await links(endpoint, tokens["probe"]),
                       "other": await links(endpoint, tokens["other"]),
                       "asked": len(questions)}

    async with await astral.connect(endpoint, token=n1["token"]) as node:
        async with await astral.connect(endpoint, token=tokens["authority"]) as host, \
                await host.serve(endpoint=f"tcp:{n1['host_ip']}:0") as svc:
            svc.mount(OP, decide)
            await step("no authorizer")

            # why a finally: an assignment that outlives the test answers for
            # every later test on the node.
            try:
                await node.auth.set_authorizer(
                    ACTION, f"astral://{ids['authority']}:{OP}", timeout=TIMEOUT)
                assigned = [(str(a.action), a.endpoint) for a in await node.auth.list_authorizers()
                            if str(a.action) == ACTION]
                policy.add("probe")
                await step("probe allowed")
                policy.clear()
                await step("no one allowed")
                policy.add("probe")
            finally:
                await node.auth.remove_authorizer(ACTION)
            removed = [str(a.action) for a in await node.auth.list_authorizers()]
            await step("removed")

    write_facts({"authorizer_answers": {
        "action": ACTION, "op": OP, "apps": ids, "tokens": tokens, "node": n1["identity"],
        "assigned": assigned, "listed_after_removal": removed,
        "steps": steps, "questions": questions}})
    shape = "; ".join(f"{k}: probe {'allowed' if v['probe']['allowed'] else 'refused'}, "
                      f"other {'allowed' if v['other']['allowed'] else 'refused'}, {v['asked']} asked"
                      for k, v in steps.items())
    print(f"driver: {shape}")


asyncio.run(main())
