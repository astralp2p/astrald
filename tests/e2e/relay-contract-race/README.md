# relay-contract-race

On four swarm nodes, every consumer app calls every remote provider app once, on
the provider's first available discovery update, once the consumer's node holds
the provider's hosted identity contract, and every call routes through the
provider's node: 12 ordered pairs, no `route_not_found`, no retry. No node
pushes a hosted identity contract to its siblings, so each consumer's node
obtains the provider's contract by sync alone.

- **after** `adopt-node` (node1 and node2 in the User's swarm, linked) ·
  **destroys** `true` — node3 and node4 join the swarm; no
  `apphost.register` pushes a hosted identity contract.
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go)
  in `drive` mode:
  - node1 and node3, then node1 and node4, learn each other's endpoint;
    node3 and node4 each join through node1, and the User answers the join
    request on node1 (`tests/e2e/internal/swarm` `JoinAndAnswer`);
  - within 30 s, `nodes.links` on every node holds a link to each other node;
  - on every node, a consumer app registered on the node asks its host for
    discovery of `relay-race` while the User answers on node1, and waits at
    most 30 s on each other node until `apphost.hosts` there names its node,
    since a member answers a discovery carried in the app's name only once
    sync delivered the app's hosted identity contract; it then opens a
    `services.discover` follow with `reach=swarm`, whose initial outcome is
    complete and granted (`follows_open_and_complete`);
  - on every node, one after another, a provider app registers, serves `echo`
    and advertises `relay-race`;
  - each consumer, on the first available update for each provider on
    another node, waits at most 30 s until `apphost.hosts` on its node names
    the provider's node, then calls its `echo` once, with no retry, and times
    the call.
- **oracle** `verify.py` — every step held; each of the 12 ordered pairs was
  called once and answered, with no error, in under 1.5 s; each provider
  served each remote consumer exactly once. The story holds again with fresh
  identities (`driver verify`).

This began as the repro of the feedback report "Swarm discovery: first
connection to a new provider fails with route_not_found" (4 siblings, 12 pairs),
with the push dropped rather than slowed. A node routes a query for an app
through the subjects of the app's hosted identity contracts it holds
(astral-docs `topics/app-routing.md`, Resolving the host). The provider's node
adds the provider's hosted identity contract to its swarm state, and every node
follows the swarm state of each node it is linked to (astrald
`mod/user/src/swarm_members.go` `onContractIndexed`,
`mod/user/src/swarm_sync.go` `followPeer`). A consumer's node therefore routes
the first call once sync delivered the contract, and the consumer waits for that
before it calls, since the discovery update may arrive first. The oracle judges
that each call routes, not which path delivered the contract.

The call budget of 1.5 s is a relayed round trip on four linked siblings: a
call over it means routing was slow, and the oracle fails it.

## The consumers' clause

Each consumer asks its host for a `DiscoverService` clause scoped to
`relay-race` with `apphost.request_contract`, and the User answers on node1
(`tests/e2e/internal/provider` `RequestClauses`). A follow therefore opens with
a complete initial outcome and no `services.not_granted`: the step
`follows_open_and_complete` fails on the notice. node1's consumer is hosted on
a Privileged node and sees every provider without a clause; the consumers of
node2 to node4 are Members, so a provider on another Member is theirs to see
through the clause's chain alone (`isSwarmCaller`,
`mod/services/src/visibility.go`).
