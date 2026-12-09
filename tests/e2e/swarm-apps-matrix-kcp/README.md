# swarm-apps-matrix-kcp

`relay-contract-race`'s matrix over kcp alone. On four siblings joined by kcp
links only, with no relay contract pushed, sync delivers every provider's
relay contract to the other nodes, and each of the 12 first calls then
answers through the provider's node, with no node asking its siblings for a
contract. This is M14 of the E2E tests exhibit, the "transports" gap: app
routing and the kcp resolver (faKZf4rCzt, related) carried by kcp links.

- **after** `swarm-four-siblings` (four siblings, every pair linked) ·
  **destroys** `true` — tcp dial and listen go off on every node, and the
  config holds for every test in the world · **config** every node
  `apphost.skip_sibling_push = true`, so no `apphost.register` pushes a relay
  contract.
- **host_listener**: each mesh app binds its handler on the test host at its
  node's `host_ip`.
- **driver** `script.py`:
  - `lib/kcponly.py` turns tcp dial and listen off on every node, gives each
    node the others' kcp rows, closes every non-kcp link and links each pair
    over kcp;
  - it taps every node's log (`lib/nodelog.py`) and starts two mesh apps on
    each node (`lib/meshapps.py`, service `m14`, `period=0`, `follow=False`):
    a provider `m14p-<node>`, which registers, serves `hello` and advertises;
    then, once all four providers are ready and, within 30 s, `apphost.hosts`
    on every node names each remote provider's node, a consumer
    `m14c-<node>`, whose targets are the three remote providers;
  - it waits at most 60 s until every consumer finished a first call to
    each remote provider, and stops the apps;
  - it records `apps_matrix_kcp`: `{join, providers_ready, unsynced,
    complete, providers, consumers, links_end, asks, taps}`.
- **oracle** `verify.py`:
  - the join settled, and every link after the join and after the calls is
    kcp;
  - the providers became ready, and no app opened a follow;
  - every node held each remote provider's relay contract within 30 s;
  - 12 of 12 first calls answered `ok`, each within 1.5 s;
  - each consumer called each remote provider once, and each provider served
    each remote consumer exactly once and called no app;
  - no consumer node logged an ask for a remote provider app's relay
    contracts;
  - every log tap is whole.

The push is off, no app follows, and no provider calls an app, so no push
carries a provider's contract. A follow in an app's name pushes the app's
relay contract to every swarm member (astral-docs
`protocols/services/ops/services.discover.md`, Discovery in an app's name).
A call pushes the caller's contract to the callee's node (astral-docs
`topics/app-routing.md`, Sending to a node over its own link). The consumers
and providers are therefore separate apps, and none of them follows. The
provider's node adds the provider's relay contract to its swarm state, and
every node follows the swarm state of each node it is linked to (astrald
`mod/user/src/swarm_members.go` `onContractIndexed`,
`mod/user/src/swarm_sync.go` `followPeer`). A node routes a query for an app
through the subjects of the app's relay contracts it holds (astral-docs
`topics/app-routing.md`, Resolving the host), so a consumer's node that holds
the contract asks no sibling for it. The ask line is
`mod/nodes/src/pull_relays.go`'s. The 1.5 s bound is a relayed round trip,
`relay-contract-race`'s call budget: no first call waits for a contract.

The consumers call their targets at start, not on a discovery update as in
`relay-contract-race`, whose providers never follow.
