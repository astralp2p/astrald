#!/usr/bin/env python3
"""Driver: an agent on node1 calls declared tools that name node2.

node1 declares the tools lib/nodeconfig.PEER_TOOLS lists, each put to the
alias lib/nodeconfig.peer_target names: PEER_ALIAS for the node ops,
PEER_APP_ALIAS for the app. The driver registers an app on node2, points
PEER_ALIAS at node2 and PEER_APP_ALIAS at the app, mints one agent on node1
with mcp.create_agent, waits until node2 names node1 as the agent's host and
node1 names node2 as the app's, and serves the app on node2, answering the
caller it reads. It then calls every peer tool as the agent over MCP.

why an app of its own: apphost.register_handler refuses the node identity
(mod/apphost/src/op_register_handler.go), so node2's own token serves nothing.
The app registers on node2 with node2's token, node2 approves it itself, its
register_auto_approve on as the harness turns it on, and the app serves with
its own token. A query names the app, not
node2, so the app tool names PEER_APP_ALIAS.

why the wait for the app's host: node1 routes a query naming the app through
the app's hosted identity contract, which node2 issues and node1 receives by
the swarm state sync alone (as app-query). The driver waits until
apphost.hosts on node1 names node2 for the app.

why the controls: node1 asks node2 nodes.links and user.list_siblings as itself,
over apphost, in this run. Both answer node1, so a refusal of the agent's tool is
evidence about the caller node2 read, and not about the op or the link.

why the wait for the host: node2 admits a relay query naming the agent only
under the hosted identity contract node1 issued the agent (mod/nodes/src/mux.go
handleRelayQuery). messaging.create_mailbox signs and indexes one on node1,
node1 adds it to its swarm state, and node2 follows that swarm state
(mod/user/src/swarm_members.go onContractIndexed, swarm_sync.go followPeer).
No step hands node2 the contract. The sync runs on its own goroutines, so the
driver waits until apphost.hosts on node2 names node1 for the agent.

why the alias goes back: a directory keeps one alias per identity, so
pointing PEER_ALIAS at node2 removes the `node2` adopt-node set, for every test
that runs after this one in the same world. PEER_APP_ALIAS is removed with it.

The driver acts and judges nothing.
"""
import asyncio
import json

import astral
from astral import querystring

from lib import jsonops
from lib.mcpclient import MCPClient, ToolError
from lib.nodeconfig import PEER_ALIAS, PEER_APP_ALIAS, PEER_APP_PATH, PEER_TOOLS
from lib.sessionio import load, write_facts

APP_OP = PEER_APP_PATH
APP_NAME = "mcp-peer"
AGENT_ALIAS = "peer-alpha"

# why a deadline on the hosts: node2 indexes the agent's hosted identity
# contract when it syncs node1's swarm state, a moment after the create, and
# node1 the app's when it syncs node2's, a moment after the registration.
HOST_DEADLINE = 30.0


def _docs(raw: bytes) -> list:
    """The objects an op streamed, unwrapped, with keys lowered."""
    out = []
    for line in raw.decode().splitlines():
        if not line.strip():
            continue
        obj = json.loads(line).get("Object")
        if isinstance(obj, dict):
            out.append({k.lower(): v for k, v in obj.items()})
    return out


async def hosts_of(admin, app: str, host: str) -> list:
    """The hosts of `app` that `admin`'s node names, once they include `host`,
    or as they stand at the deadline."""
    deadline = asyncio.get_running_loop().time() + HOST_DEADLINE
    while True:
        docs = await jsonops.stream(admin, querystring.build(
            "apphost.hosts", {"app": app, "out": "json"}))
        hosts = [d["Object"].lower() for d in docs]
        if host.lower() in hosts or asyncio.get_running_loop().time() > deadline:
            return hosts
        await asyncio.sleep(0.2)


async def prepare(n1: dict, n2: dict, made: dict) -> dict:
    """The app on node2, the aliases, the agent, the hosts node2 names for the
    agent and node1 for the app, and node1's own answers from node2. `made`
    receives the app's identity as soon as it exists, for restore_aliases."""
    # why node2's own token: an app registers on the node its caller is
    # connected to, and node2 approves the registrations it files
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        app = await c.apphost.register(name=APP_NAME)
    made["app"] = str(app.identity)
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        await c.call_raw(f"dir.set_alias?identity={n2['identity']}"
                         f"&alias={PEER_ALIAS}&out=json")
        await c.dir.set_alias(made["app"], PEER_APP_ALIAS)
        agent = _docs(await c.call_raw(
            f"mcp.create_agent?alias={AGENT_ALIAS}&out=json"))[0]
        links = await jsonops.stream(c, "nodes.links?out=json",
                                     target=n2["identity"])
        siblings = await jsonops.stream(c, "user.list_siblings?out=json",
                                        target=n2["identity"])
        app_hosts = await hosts_of(c, made["app"], n2["identity"])
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c:
        hosts = await hosts_of(c, agent["identity"], n1["identity"])
    return {"agent": agent["identity"].lower(), "token": agent["token"],
            "app": made["app"].lower(), "app_token": app.token,
            "hosts": hosts, "app_hosts": app_hosts,
            "control_links": len(links),
            "control_siblings": len(siblings)}


def call_tools(n1: dict, token: str) -> dict:
    """Every peer tool, called as the agent: what it answered or refused."""
    calls = {}
    with MCPClient(n1["mcp_url"], token) as agent:
        tools = sorted(t["name"] for t in agent.list_tools())
        for path, tool in PEER_TOOLS.items():
            try:
                out = agent.call_tool(tool, {})
                calls[path] = {"answered": True, "result": out}
            except ToolError as e:
                calls[path] = {"answered": False, "detail": str(e)[:400]}
    return {"tools": tools, "calls": calls}


async def restore_aliases(n1: dict, n2: dict, made: dict) -> None:
    """node1's alias for node2 back to the one adopt-node set, and no alias
    for the app."""
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        await c.dir.set_alias(n2["identity"], "node2")
        if made.get("app"):
            await c.dir.remove_alias(made["app"])


async def drive(n1: dict, n2: dict, made: dict):
    facts = {"node1": n1["identity"].lower(), "node2": n2["identity"].lower()}
    facts.update(await prepare(n1, n2, made))

    # why the app's own token: apphost.register_handler registers under the
    # query's caller and refuses the node identity, so the handler answers
    # for the app, and the app tool names the app.
    async with await astral.connect(n2["endpoint"],
                                    token=facts.pop("app_token")) as host:
        heard = []

        async def answer_caller(q):
            heard.append(str(q.caller).lower())
            async with await q.accept() as stream:
                await stream.send(q.caller)
                await stream.send_eos()

        # why host_ip: node2 dials the app, and the default listener, a
        # unix socket or 127.0.0.1, is on the host only in a local world
        async with await host.serve(endpoint=f"tcp:{n2['host_ip']}:0") as svc:
            svc.mount(APP_OP, answer_caller)
            facts.update(await asyncio.to_thread(call_tools, n1, facts["token"]))
    facts["app_heard"] = heard
    del facts["token"]
    write_facts(facts)

    print("driver: " + ", ".join(
        f"{path} {'answered' if c['answered'] else 'refused'}"
        for path, c in facts["calls"].items()) + f"; the app heard {heard}")


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    made = {}
    try:
        await drive(n1, n2, made)
    finally:
        await restore_aliases(n1, n2, made)


asyncio.run(main())
