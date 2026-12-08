# services-app-call

An app on node1 discovers a provider app on node2 and calls it by the
provider's app identity, routed node1 → node2.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go) in
  `drive` mode: register a provider app on node2 that advertises `player` and
  serves a stand-in `player.state`; register a front-end app on node1 with a
  `player` discovery permit in its contract (`ContractPermits`); find the
  provider with `reach=swarm`; call it by
  its app identity, with no relink, and check the provider saw the front-end
  as caller.
- **oracle** `verify.py` — every step held, plus the same round trip with fresh
  identities (`driver verify`).
- **hosts** — once the call routes, `apphost.hosts` on node1 names node2 alone
  as the provider's host (`hosts_names_node2`).

A node routes to an app on another node through the app's relay contract.
The sibling sync pushes it when a link to a swarm member first comes up
(`mod/user/src/sync.go`, `syncAppContracts`), and `apphost.register` pushes it
to the linked siblings when the app registers (`mod/apphost/src/op_register.go`). The
provider here registers after the two-nodes link exists, so only the
registration's push can make it reachable from node1.

The front-end's discovery permit authorizes nothing on master. The node signs
it into the node→app contract, and the authorization walk then reaches the
node, which `AuthorizeServiceDiscovery` refuses
(`mod/user/src/authorize_service_discovery.go`). The front-end finds the
provider because it is an app hosted on a swarm node and the provider's
binding is open (`isSwarmCaller`, `mod/services/src/visibility.go`).
