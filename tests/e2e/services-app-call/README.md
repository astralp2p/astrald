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

A node routes to an app on another node through the app's hosted identity
contract. The app's node adds the contract to its swarm state when
`apphost.register` indexes it, and every linked member follows that swarm state
(`mod/user/src/swarm_members.go` `onContractIndexed`,
`mod/user/src/swarm_sync.go` `followPeer`). The provider here registers after
the two-nodes link exists, so only that sync can make it reachable from node1.

The front-end holds no discovery permission: a contract no longer grants an
app `DiscoverServiceAction` (only the User and a swarm manager hold it,
`mod/user/src/authorizers.go`, `mod/services/src/authorizers.go`), so the
front-end asks for no clause. The provider's binding is open and the front-end
is hosted on node1, so it is a swarm caller and finds the provider all the same
(`isSwarmCaller`, `mod/services/src/visibility.go`); its discovery names
`player` in `services.not_granted`, which this test does not judge. The test
no longer runs the discovery under a clause granted to the front-end.
