# services-app-call

An app on node1 discovers a provider app on node2 and calls it by the
provider's app identity, routed node1 → node2.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go) in
  `drive` mode: register a provider app on node2 that advertises `player` and
  serves a stand-in `player.state`; register a front-end app on node1; find the
  provider with `reach=swarm`; call it by
  its app identity, with no relink, and check the provider saw the front-end
  as caller.
- **oracle** `verify.py` — every step held, plus the same round trip with fresh
  identities (`driver verify`).
- **hosts** — once the call routes, `apphost.hosts` on node1 names node2 alone
  as the provider's host (`hosts_names_node2`).

A node routes to an app on another node through the app's relay contract.
The app's node adds the contract to its swarm state when `apphost.register`
indexes it, and every linked member follows that swarm state
(`mod/user/src/swarm_members.go` `onContractIndexed`,
`mod/user/src/swarm_sync.go` `followPeer`). The provider here registers after
the two-nodes link exists, so only that sync can make it reachable from
node1.

The front-end holds no discovery permit: `apphost.register` asks for none, and
the permit steps wait for E2E-RESTORE. The front-end finds the
provider because it is an app hosted on a swarm node and the provider's
binding is open (`isSwarmCaller`, `mod/services/src/visibility.go`).
