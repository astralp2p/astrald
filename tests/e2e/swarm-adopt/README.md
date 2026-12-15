# swarm-adopt

The User brings a fresh node into the swarm with one `user.adopt` call, on the
node that holds the User's key and on a member that does not. On the first the
call alone claims the node; on the second the adoption waits until the User
answers where the key is. A node that is a member already is refused.

- **after** `bootstrap-user-software-key` (node1 holds the User's key) ·
  **nodes** `node1`, `sa2`, `sa3`, `sa4` · **destroys** `true` — the swarm now
  holds three more nodes, and `swarm-roster-sync` and `swarm-member-restart`
  compare exact rosters, so no test may follow this one in its world. `sa2`,
  `sa3` and `sa4` are this scenario's own nodes, fresh in whatever world it
  runs in, and no other test names them: the planner may put it in the world
  of `adopt-node`, which has taken `node2` in by then, and the scenario does
  not mind. It judges the roster of node1 as a superset for the same reason.
- **driver** `script.py` — node1 and sa2 learn each other's endpoint (a
  local world has no LAN to find a fresh node on), and the User calls
  `user.adopt` on node1 for sa2 (`lib.swarm.adopt`); node1 asks sa2 to join
  through it, and sa2 signs the proposal of its membership while the User's
  call approves it. The call is repeated for sa2. sa3 joins through node1
  (`lib.swarm.admit`), so it is a member without the key. The User, with a
  token minted on sa3, calls `user.adopt` there for sa4 and the call
  waits. Once sa3 holds sa4's signature, polled for up to 30 s, and 2 s
  after it, the driver records what sa4 and sa3 hold, then answers the
  request on node1 (`lib/joinreq.py`, `answer_join`), where the key is, and the
  adoption returns.
- **oracle** `verify.py` — the first call answered the User's membership of
  sa2, and the repeat was refused as `node is already a swarm member`; while
  the adoption through sa3 waited, it had not ended, sa4 was `fresh`,
  sa3 listed one request of sa4, open, with one signature of sa4 and no
  membership of it; the answer on node1 completed it. On each node's own token,
  within 60 s, sa2 and sa4 are `claimed` by the User with a Membership
  alone, and every node lists node1, sa2, sa3 and sa4, holds the User's one
  membership of each, and one fulfilled join request of each of sa2, sa3
  and sa4: the refused repeat filed none. sa2 is linked to node1, sa3 to
  node1 and sa4, sa4 to sa3, so each adopted node follows the
  SwarmState of the member that carried it.

`user.adopt` runs no join protocol of its own (`OpAdopt`, `mod/user/src/op_adopt.go`):
it asks the node, as the member, to run `user.join` through the member, and the
join files the request, the proposal and both signatures in SwarmState. When the
caller is the User, the member answers the request as the User once the node has
signed, which needs the User's key (`user.adopt`, design D124). Without the key
the request stays open until `user.answer_request` on a node that holds it, and
the call returns the membership that answer signed. The call of the member or
its manager on a member that holds ManageSwarmAction issues the membership
with the member's node key (`swarm-holder-adopt`); on any other member it
waits for the User, as here, and an AdminSwarm delegate is refused
(`TestAdoptRefusesAdminSwarmDelegate`).

A claimed node that no member holds is refused by the node itself, as `node
already claimed`: `adopt-claimed-node` pins that.
