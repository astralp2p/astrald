#!/usr/bin/env python3
"""Driver: an agent reaches its peers through the MCP door and no node ops.

An agent is served the five mail tools and the tools its deployment declares.
A declared tool puts a fixed query as the agent, and a deployment may point
one at any path. Every astrald operation is mounted behind one router —
mod/shell mounts each module's op router as a scope and answers on the node's
own identity — so a tool pointed at the node would reach all of them. mod/mcp
marks its queries with astral.OriginMCP and mod/shell refuses that origin. The
harness declares one tool per node operation in lib/nodeconfig.NODE_OP_TOOLS.

A declared tool asks the node no authorization action: its target decides whom
it answers. Mail asks mod.messaging.send_message_action of the sender and
mod.messaging.receive_message_action of the recipient. The harness points both at an
external authority on the node's own loopback port. This driver serves that
authority: it admits alpha and beta to each other, and nothing else.

The driver acts and judges nothing: it mints three agents over apphost, asks
the node itself for what two of the node ops answer a holder of the node token,
calls the node-op tools as alpha over MCP, sends to an agent the authority does
not admit, runs one exchange between the two agents it does, and records every
question the authority was asked.

why the control calls: "refused" and "does not exist" leave a caller holding
the same nothing. Recording mcp.list_agents and messaging.create_mailbox
answered over apphost, in this same run and on this same node, shows the two
ops are mounted and answer someone, so their refusal over MCP is not an
unmounted op's. The node token holds mod.mcp.manage_agent_action, which
mcp.create_agent and mcp.list_agents ask, and mod.messaging.manage_mailbox_action,
which messaging.create_mailbox asks; alpha holds neither, and the control does
not claim otherwise.

why the exchange is sequential: a message is stored in the recipient's inbox by
the recipient's node (mod/messaging RouteQuery), so beta collects it on its
next wait, and reads the body with read_messages. Neither agent has to be
running while the other writes.
"""
import asyncio
import json

import astral

from lib.authority import RECEIVE, SEND, Authority
from lib.mcpclient import MCPClient, ToolError
from lib.nodeconfig import NODE_OP_TOOLS
from lib.sessionio import load, write_facts

ASK = "alpha-asks-0xC0FFEE"
ANSWER = "beta-answers-0xBEEF"


def _docs(raw: bytes) -> list:
    """The objects an op streamed, unwrapped.

    An op answers one JSON document per line, each a {Type, Object} envelope.
    Keys are lowered so a driver reads `token`, not `Token`.
    """
    out = []
    for line in raw.decode().splitlines():
        if not line.strip():
            continue
        doc = json.loads(line)
        obj = doc.get("Object", doc)
        # the stream ends with an eos envelope carrying a null object
        if isinstance(obj, dict):
            out.append({k.lower(): v for k, v in obj.items()})
    return out


async def mint(client, alias: str) -> dict:
    raw = await client.call_raw(f"mcp.create_agent?alias={alias}&out=json")
    return _docs(raw)[0]


async def main():
    doc = load()
    n1 = doc["nodes"]["node1"]
    # why: the authority and the MCP server are config the harness renders
    # for its own nodes; an attached daemon has neither, and the test means
    # nothing against a node that dials no authority of ours
    missing = [f for f in ("authority_url", "mcp_url") if not n1.get(f)]
    if missing:
        raise SystemExit(f"node1 has no {', '.join(missing)}: this world "
                         "renders no authority or MCP server for it "
                         "(an attached daemon); run mcp-origin in a local "
                         "or Docker world")

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        alpha = await mint(c, "alpha")
        beta = await mint(c, "beta")
        gamma = await mint(c, "gamma")

        # mcp.agent is the op the dashboard reads per agent, and the record it
        # answers must not carry the agent's token.
        read_beta = _docs(await c.call_raw(
            f"mcp.agent?identity={beta['identity']}&out=json"))[0]
        read_gamma = _docs(await c.call_raw(
            f"mcp.agent?identity={gamma['identity']}&out=json"))[0]

        # the control: the same ops, asked of the same node over apphost with
        # the node token
        control = _docs(await c.call_raw("mcp.list_agents?out=json"))
        minted = _docs(await c.call_raw(
            "messaging.create_mailbox?out=json"))[0]

    a, b, g = (x["identity"].lower() for x in (alpha, beta, gamma))
    facts = {
        "control_agents": len(control),
        "control_identity": minted.get("identity", ""),
        "read_beta": read_beta,
        "read_gamma": read_gamma,
        "alpha": a,
        "beta": b,
        "gamma": g,
        "ask": ASK,
        "answer": ANSWER,
        "refusals": {},
        "exchange": {},
    }

    # alpha and beta may send to and receive from each other; gamma is
    # admitted to nothing, which is what an agent is until an authority says
    # otherwise.
    authority = Authority(n1["authority_url"], {
        (SEND, a, b), (RECEIVE, b, a),
        (SEND, b, a), (RECEIVE, a, b),
    })
    try:
        await exercise(n1, alpha, beta, gamma, facts)
    finally:
        authority.close()
    facts["questions"] = authority.questions
    write_facts(facts)

    refused = sum(1 for r in facts["refusals"].values() if r["refused"])
    x = facts["exchange"]
    print(f"driver: {refused}/{len(NODE_OP_TOOLS)} node ops refused to an agent; "
          f"unadmitted agent refused={facts['unadmitted']['refused']}; "
          f"authority asked {len(authority.questions)} questions; "
          f"beta heard {x['beta_heard']!r}, alpha got {x['alpha_got']!r}")


async def exercise(n1, alpha, beta, gamma, facts):
    with MCPClient(n1["mcp_url"], alpha["token"]) as agent_alpha:
        facts["tools"] = sorted(t["name"] for t in agent_alpha.list_tools())

        for op, tool in NODE_OP_TOOLS.items():
            try:
                out = agent_alpha.call_tool(tool, {})
                # answered: record it, so the oracle reports an open guard
                # rather than a missing assertion. answered_error holds the
                # texts of the error_message objects the op answered, the
                # refusals it gives in-band, past the guard.
                facts["refusals"][op] = {"refused": False,
                                         "detail": json.dumps(out)[:400],
                                         "answered_error": _error_texts(out)}
            except ToolError as e:
                facts["refusals"][op] = {"refused": True, "detail": str(e)[:400]}

        # an agent the authority does not admit is unreachable, and unreachable
        # the way an identity the node never heard of is
        try:
            out = agent_alpha.call_tool("send_message", {
                "to": gamma["identity"], "content": ASK,
            })
            facts["unadmitted"] = {"refused": False,
                                   "detail": json.dumps(out)[:400]}
        except ToolError as e:
            facts["unadmitted"] = {"refused": True, "detail": str(e)[:400]}

        asked = _structured(agent_alpha.call_tool("send_message", {
            "to": beta["identity"], "content": ASK,
        }))

        # beta waits, then reads: the park answers what arrived without its
        # body, and reading is the separate act that hands one out.
        with MCPClient(n1["mcp_url"], beta["token"]) as agent_beta:
            waited = _structured(agent_beta.call_tool(
                "wait", {"timeout_secs": 10}))
            envelope = (waited.get("messages") or [{}])[0]
            heard = _structured(agent_beta.call_tool("read_messages", {
                "ids": [{"box": envelope.get("box"), "id": envelope.get("id")}],
            }))
            beta_msg = (heard.get("messages") or [{}])[0]

            # the reply names the message it answers
            agent_beta.call_tool("send_message", {
                "to": beta_msg.get("sender", alpha["identity"]),
                "content": ANSWER,
                "parent_id": beta_msg.get("id"),
            })

        back = _structured(agent_alpha.call_tool("wait", {"timeout_secs": 10}))
        reply_env = (back.get("messages") or [{}])[0]
        got = _structured(agent_alpha.call_tool("read_messages", {
            "ids": [{"box": reply_env.get("box"), "id": reply_env.get("id")}],
        }))
        alpha_msg = (got.get("messages") or [{}])[0]

    facts["exchange"] = {
        "beta_timed_out": waited.get("timed_out"),
        "beta_waited": [m.get("id") for m in (waited.get("messages") or [])],
        "beta_heard": beta_msg.get("content"),
        "beta_sender": beta_msg.get("sender"),
        "alpha_sender_expected": alpha["identity"],
        "alpha_got": alpha_msg.get("content"),
        "alpha_asked": asked.get("id"),
        "reply_parent": alpha_msg.get("parent_id"),
    }


def _structured(result: dict) -> dict:
    """The tool's structured output, whichever field the SDK put it in."""
    if "structuredContent" in result:
        return result["structuredContent"]
    for c in result.get("content", []):
        if isinstance(c, dict) and c.get("type") == "text":
            try:
                return json.loads(c["text"])
            except (ValueError, KeyError):
                continue
    return {}


def _error_texts(result: dict) -> list:
    """The texts of the error_message objects a tool answered."""
    objects = _structured(result).get("objects") or []
    return [o.get("Object") for o in objects
            if isinstance(o, dict) and o.get("Type") == "error_message"]


asyncio.run(main())
