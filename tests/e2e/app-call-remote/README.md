# app-call-remote

A greeter app on node2 serves `hello`; a visitor app on node1 calls it by the
greeter's app identity, across the link, and is greeted as itself. Each app
has its own identity, token and client.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go) in
  `drive` mode:
  - node2 registers the greeter (`apphost.register`), and the greeter serves
    `hello` through `apps.ServeWith` on a client of its own token on node2;
  - `apphost.hosts` on node1 names node2 as the greeter's host within 30 s;
  - node1 registers the visitor, and `apphost.hosts` on node2 names node1 as
    the visitor's host within 30 s;
  - the visitor queries `hello` with the greeter's app identity as target,
    once; the greeter answers `hello, <caller>` with the caller node2
    delivered.
- **oracle** `verify.py` — every step held, plus the same story with fresh
  identities (`driver verify`).

node1 routes a query for the greeter through the greeter's hosted identity contract
(`mod/apphost/src/query_preprocessor.go`). node2 adds that contract to its
swarm state when `apphost.register` indexes it, and node1 follows node2's
swarm state (`mod/user/src/swarm_members.go` `onContractIndexed`,
`mod/user/src/swarm_sync.go` `followPeer`). The sync is the only path of the
contract to node1, so a call made before it arrives fails with
`route_not_found`. The driver waits, within 30 s, until `apphost.hosts` on
node1 names node2 for the greeter, and then calls once, with no retry.

node1 relays the visitor's query to node2 in the visitor's name, and node2
admits the relay only under the hosted identity contract node1 issued the visitor
(`mod/nodes/src/mux.go` `handleRelayQuery`). That contract also reaches node2
by the sync alone, and a relay node2 cannot authorize is refused with code 1.
The driver therefore also waits, within 30 s, until `apphost.hosts` on node2
names node1 for the visitor, and node2 then delivers the visitor as the
caller.

The driver calls the greeter once its registration hook has run: the
registrar reports `Ready` as soon as it binds, before it attaches a handler,
and a hook runs only after the attach (astral-go `lib/apps/registrar.go`).

`services-app-call` also calls an app on node2 from node1. It reaches the
provider through swarm discovery, runs both apps in one process on the
process-global client, and retries the call for 15 s; this test runs each app
on its own client, uses no discovery, and calls once.

The greeter's handler ends with the driver, as `apphost.bind` removes it when
its session closes. The apps' identities, tokens and hosted identity contracts stay on
node1 and node2.
