# swarm-apps-matrix-kcp

`relay-contract-race`'s matrix over kcp alone. On four siblings joined by kcp
links only, sync delivers every provider's and every consumer's hosted identity
contract to the other nodes, and each of the 12 first calls then answers through
the provider's node. This is M14 of the E2E tests exhibit, the "transports" gap:
app routing and the kcp resolver (faKZf4rCzt, related) carried by kcp links.

- **after** `swarm-four-siblings` (four siblings, every pair linked) ·
  **destroys** `true` — tcp dial and listen go off on every node.
- **host_listener**: each mesh app binds its handler on the test host at its
  node's `host_ip`.
- **driver** `script.py`:
  - `lib/kcponly.py` turns tcp dial and listen off on every node, gives each
    node the others' kcp rows, closes every non-kcp link and links each pair
    over kcp;
  - it starts two mesh apps on each node (`lib/meshapps.py`, service `m14`,
    `period=0`, `follow=False`): a provider `m14p-<node>`, which registers,
    serves `hello` and advertises;
    then, once all four providers are ready, the driver registers a consumer
    app on each node with the node's token (`lib/meshapps.py` `register`),
    and once, within 30 s, `apphost.hosts` on every node names each remote
    provider's and each remote consumer's node, it starts a consumer
    `m14c-<node>` that serves as that app (`APP_TOKEN`), whose targets are
    the three remote providers;
  - it waits at most 60 s until every consumer finished a first call to
    each remote provider, and stops the apps;
  - it records `apps_matrix_kcp`: `{join, providers_ready, unsynced,
    complete, providers, consumers, links_end}`.
- **oracle** `verify.py`:
  - the join settled, and every link after the join and after the calls is
    kcp;
  - the providers became ready, and no app opened a follow;
  - every node held each remote provider's and each remote consumer's hosted
    identity contract within 30 s;
  - 12 of 12 first calls answered `ok`, each within 1.5 s;
  - each consumer called each remote provider once, and each provider served
    each remote consumer exactly once and called no app.

No step pushes a hosted identity contract. An app's node adds the app's hosted
identity contract to its swarm state, and every node follows the swarm state of
each node it is linked to (astrald `mod/user/src/swarm_members.go`
`onContractIndexed`, `mod/user/src/swarm_sync.go` `followPeer`; astral-docs
`topics/app-routing.md`, Reach). A node routes a query for an app through the
subjects of the app's hosted identity contracts it holds (Resolving the host),
and the provider's node admits the query the consumer's node relays only under
the consumer's hosted identity contract (Authorizing the relay). A consumer
calls as soon as it starts, so the driver registers the consumers itself and
starts them only once every node holds both sets of contracts. The consumers and
providers are separate apps, and none of them follows, so a provider's served
calls name the consumers alone. The 1.5 s bound is a relayed round trip,
`relay-contract-race`'s call budget: no first call waits for a contract.

The consumers call their targets at start, not on a discovery update as in
`relay-contract-race`, whose providers never follow.
