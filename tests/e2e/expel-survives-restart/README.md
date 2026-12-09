# expel-survives-restart

The User has banned node3 from a three-node swarm, then all three nodes
restart, and the ban holds: node3 is still out of every roster and cannot link
back in, and the two remaining members form the swarm again.

- **after** `expel-propagation` (the end state of that test: node3 expelled
  by the User on node1, node1 and node2 hold the ban, node3 is `unclaimed`) ·
  **restart** `node1`, `node2`, `node3` · **destroys** — a restart replaces
  every node's process.
- **driver** `script.py` — changes nothing. It waits until the ban has
  settled (node1 and node2 hold the User's ban on node3 and list only node1
  and node2; node3 reads `unclaimed`), then records the remaining members and
  each node's restart count, and the ID of the ban's SwarmState entry on
  node1.
- **runner** — restarts the three nodes between driver and oracle.
- **oracle** `verify.py`, by its own reads —
  - each node was restarted exactly once;
  - node1 (User token) and node2 (own token): the SwarmState
    (`lib/swarmstate.py`) holds exactly one expulsion, the entry of the
    User's ban on node3 the driver recorded on node1, and
    `user.list_expelled`, which reads the store, is exactly that ban; within
    60 s `user.swarm_status` lists exactly
    node1 and node2, each marks the other linked, and `user.list_siblings`
    lists exactly the other one;
  - node3: `user.info` answers `unclaimed` — not `claimed` (its cleared
    contract stayed cleared) and not `fresh` (the ownership history and the
    manager stayed, `mod/sys/src/state.go`) — and its own gate denies
    `user.swarm_status`;
  - node3's `user.join` to node1 is refused with "identity expelled from
    swarm" or ends unavailable (code 7): node1 keeps answered bans in memory
    only, so after the restart it admits node3's link until node3 answers the
    redelivered ban, then refuses node3's links, which can close the link the
    join rides on. A successful join fails;
  - node3's join through node1, with the User answering there, ends the same
    way (refused as expelled, or unavailable) and never as a membership;
    afterwards neither roster has node3, node1 holds no open join request of
    node3 and node3 is still `unclaimed`.

A ban is an entry of SwarmState, and every node rebuilds its ban set from the
store when it starts (`mod/user/src/swarm_store.go` loadSwarmState);
`expel-propagation` already proves the ban reaches node2 and node3. This test
is the part that a restart could lose: a ban read only from memory, an active
contract that returns, or a roster that re-admits the banned node.

node3 does not keep its own ban across the restart. Its active contract is
cleared, and the SwarmState of a node without a user admits no entry
(`admitSwarmEntry`), so its ban set is empty after the restart. The refusal
of a new membership therefore rests on node1 and node2, and the oracle does
not ask node3 to refuse one (`OpAcceptMembership`).

## Place in the plan

`expel-propagation` continues `swarm-roster-sync`'s world, and this test
continues `expel-propagation`'s, so all three share one world. It is a
destroyer because it restarts every node; a test that follows it needs the
expelled, restarted swarm as its start.

## Why the world stops every node before it starts any

`restart = [node1, node2, node3]` used to restart the nodes one after the
other, each while its siblings still ran. A node that came back without its
bans relearned them: the siblings follow each other's swarm state, the bans
among its entries (`followPeer`, `mod/user/src/swarm_sync.go`), so a ban that
no node loaded from storage was healed within a second, and the oracle could
not tell.
`LocalWorld._restart` (`tests/lib/worlds/local.py`) and `DockerWorld.restart`
(`tests/lib/worlds/docker.py`) now stop all the named nodes, then start them
in order. A single-node restart behaves as before.
