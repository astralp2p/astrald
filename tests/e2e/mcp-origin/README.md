# mcp-origin — an agent reaches its peers and no node operations

An agent is served the five mail tools and the tools its deployment declares in
`mcp.yaml`. No built-in tool puts a query. A declared tool puts a fixed query as
the agent, and a deployment may point one at any path. Every astrald operation
sits behind one router: mod/shell mounts each loaded module's op router as a
scope and answers on the node's own identity, so a tool pointed at the node
would reach every one of them, the `messaging.*` ops included.

mod/mcp marks the queries it routes with `astral.OriginMCP`, and mod/shell
refuses that origin before reaching the scopes. Every `messaging.*` op refuses
it again on its own.

Every node that serves MCP declares one tool per node operation in
`lib/nodeconfig.py` `NODE_OP_TOOLS`: `shell.shell`, `mcp.list_agents` and
`messaging.create_mailbox`, each put to `localnode`. alpha calls each of them
over MCP, and the node token asks the last two over apphost as a control.

## What this proves that the unit tests do not

The unit tests hold each half — that `launch` stamps, that mod/shell refuses a
stamped query. Neither runs the path between them: a real bearer token, the real
streamable-HTTP listener, a tool read from `mcp.yaml`, `core.Router`, and
whichever router claims the target. This drives that path.

The oracle also requires the agent's tool set to be exactly the five mail tools
and the tools the node declares: the three node-op tools and the
`PEER_TOOLS` that `mcp-peer` calls. A tool that routes whatever query an agent
names fails the test.

## Why the driver serves an authority

A declared tool asks the node no authorization action: its target decides whom
it answers. A message proceeds only when `mod.messaging.send_message_action` is
granted to its sender and `mod.messaging.receive_message_action` to its
recipient. No handler grants either, so a node carries no message unless an
external authority does. The harness names one for every local or Docker node in
`auth.yaml`, at the node's own leased port on its `host_ip` (`authority_url` in
`session.json`); an unserved port refuses.

The driver serves it. It admits alpha and beta to each other in both
directions, and nothing else, and it records every question with its answer.
The oracle checks that record first: the refusal of gamma is evidence only if
the authority was asked and refused it, and the exchange is evidence only if
the authority was asked, naming the right actor, and admitted it. The record
also shows that the authority is asked the two mail actions and nothing else.

A node that still asked an authorization action before a declared tool routed
would refuse the tool with `unknown target`, since no handler and no configured
authority grants it. `unknown target` does not count as the refusal under
test, so such a node fails.

## Which refusals show the origin guard

Each node op also refuses a caller that does not hold its action, and alpha
holds none: neither `mod.shell.open_shell_action`, nor
`mod.mcp.manage_agent_action`, nor `mod.messaging.manage_mailbox_action`. The
ops refuse a missing action in two different ways, and only one of them reads
like the guard.

`shell.shell` rejects the query when `mod.shell.open_shell_action` is not
granted, the same `query rejected` the origin guard in mod/shell gives. Its
refusal over MCP is therefore not told apart from a refusal for a missing
action.

`mcp.list_agents` and `messaging.create_mailbox` accept the query and answer an
error object instead: `not permitted` for a missing
`mod.mcp.manage_agent_action` or `mod.messaging.manage_mailbox_action`, or
`origin not allowed: mcp` from `messaging.create_mailbox`'s own origin
check. The driver records an answered
error object as answered, not refused, and keeps the texts of its
`error_message` objects as `answered_error`, so the refusals of these two ops
are the origin guard's. Without the guard, the oracle fails with "the shell
guard did not reject the query" and names `answered_error`: the op's own
refusal, past the guard. Only these two ops count as evidence of the guard in
the oracle's verdict; `shell.shell` must be refused too, and is not told apart.

That evidence depends on both ops answering their refusals in-band. If either
switched to rejecting the query, its refusal would read like the guard's, and
the evidence that the guard refuses alpha would vanish without the test failing.

The guard refuses before any scope is reached, so an op that was never mounted
would read as refused too. The driver therefore asks the same two ops over
apphost, with the node token, in the same run: `mcp.list_agents` must name the
three agents the driver minted, and `messaging.create_mailbox` must mint an
identity. The node token holds `mod.mcp.manage_agent_action` and
`mod.messaging.manage_mailbox_action`, which they ask. The control is the node
token, not alpha, which holds neither. It shows that the ops are mounted and
answer; it does not show that an alpha holding them would be refused by the
origin alone.

The oracle also requires each failure to *read* as a refusal. A timeout, a 401
or a dead listener would otherwise keep this green while the MCP server
stopped answering.

## Why an exchange is in here

A guard that refused everything would satisfy every check above and destroy the
product. alpha mails beta through the MCP tools and beta replies, so the test
fails if the fix takes agent-to-agent with it. The mail tools reach
mod/messaging by direct calls under the bearer's identity, not through a query,
so the origin guard never stands between them.
