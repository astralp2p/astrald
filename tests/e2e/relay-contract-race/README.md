# relay-contract-race

On four swarm nodes, every consumer app calls every remote provider app once, on
the provider's first available discovery update, once the consumer's node holds
the provider's hosted identity contract, and every call routes through the
provider's node: 9 ordered pairs, no `route_not_found`, no retry. The consumers
sit on node1, node3 and node4, the nodes that hold the manager role; node2, a
Member, hosts a provider alone (see "The consumers" below). No node
pushes a hosted identity contract to its siblings, so each consumer's node
obtains the provider's contract by sync alone.

- **after** `adopt-node` (node1 and node2 in the User's swarm, linked) ·
  **destroys** `true` — node3 and node4 join the swarm; no
  `apphost.register` pushes a hosted identity contract.
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go)
  in `drive` mode:
  - node1 and node3, then node1 and node4, learn each other's endpoint;
    node3 and node4 each join through node1 asking for `manage_swarm`, and the
    User answers the join request on node1 (`tests/e2e/internal/swarm` `JoinAndAnswer`);
  - within 30 s, `nodes.links` on every node holds a link to each other node;
  - on node1, node3 and node4, a consumer app registered on the node waits at
    most 30 s on each other node until `apphost.hosts` there names its node,
    since a member answers a discovery carried in the app's name only once
    sync delivered the app's hosted identity contract; it then opens a
    `services.discover` follow with `reach=swarm`, whose initial outcome is
    complete (`follows_open_and_complete`);
  - on every node, one after another, a provider app registers, serves `echo`
    and advertises `relay-race`;
  - each consumer, on the first available update for each provider on
    another node, waits at most 30 s until `apphost.hosts` on its node names
    the provider's node, then calls its `echo` once, with no retry, and times
    the call.
- **oracle** `verify.py` — every step held; each of the 9 ordered pairs was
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

## The consumers

A consumer asks for no clause. Since the auth rework (#835) a
`DiscoverService` clause grants nothing to an app at hop > 0, because no
ChainRoot role maps it, so no app or node gets a discovery on another node by
contract. What decides is the caller's standing on its own node and that node's standing
on the node that answers: a member answers the discovery another member carries
with its open offerings (`admitCarry`, `mod/services/src/op_discover.go`), the
app's node shows them to an app it hosts (`isSwarmCaller`,
`mod/services/src/visibility.go`), and the follow's initial outcome is complete.
It still carries a `services.not_granted` for `relay-race`, since that notice
names the services the caller holds no clause for and none can hold one; the
step ignores it and the calls prove the consumer sees every provider.

node1 holds the manager role through `user.bootstrap`, and node3 and node4 join
with `manage_swarm`. node2 joined as a Member by `adopt-node`. It hosts a
provider and no consumer, which leaves 3 consumers times 3 remote providers. A
consumer on a Member finds the open providers too; the in-process test
`TestAppOnAMemberNodeFindsOpenProvidersOfTheSwarm` holds that.
