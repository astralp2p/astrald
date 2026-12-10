# swarm-adopt

The User brings a fresh node into the swarm with one `user.adopt` call, on the
node that holds the User's key and on a member that does not. On the first the
call alone claims the node; on the second the adoption waits until the User
answers where the key is. A node that is a member already is refused.

- **after** `bootstrap-user-software-key` (node1 holds the User's key) ·
  **nodes** `node1`, `node2`, `node3`, `node4` · **destroys** `true` — the
  swarm now holds three more nodes, and `swarm-roster-sync` and
  `swarm-member-restart` compare exact rosters, so no test may follow this one
  in its world. It is a sibling of `adopt-node`, which takes node2 in with
  `user.join`, so the planner gives it a world of its own, replaying
  `bootstrap-user-software-key`.
- **driver** `script.py` — node1 and node2 learn each other's endpoint (a
  local world has no LAN to find a fresh node on), and the User calls
  `user.adopt` on node1 for node2 (`lib.swarm.adopt`); node1 asks node2 to join
  through it, and node2 signs the proposal of its membership while the User's
  call approves it. The call is repeated for node2. node3 joins through node1
  (`lib.swarm.admit`), so it is a member without the key. The User, with a
  token minted on node3, calls `user.adopt` there for node4 and the call
  waits 8 s. The driver records what node4 and node3 hold, then answers the
  request on node1 (`lib/joinreq.py`, `answer_join`), where the key is, and the
  adoption returns.
- **oracle** `verify.py` — the first call answered the User's membership of
  node2, and the repeat was refused as `node is already a swarm member`; while
  the adoption through node3 waited, it had not ended, node4 was `fresh`,
  node3 listed one request of node4, open, with one signature of node4 and no
  membership of it; the answer on node1 completed it. On each node's own token,
  within 60 s, node2 and node4 are `claimed` by the User with the member tier
  alone, and every node lists exactly node1 to node4, holds the User's one
  membership of each, and one fulfilled join request of each of node2, node3
  and node4: the refused repeat filed none. node2 is linked to node1, node3 to
  node1 and node4, node4 to node3, so each adopted node follows the
  SwarmState of the member that carried it.

`user.adopt` runs no join protocol of its own (`OpAdopt`, `mod/user/src/op_adopt.go`):
it asks the node, as the member, to run `user.join` through the member, and the
join files the request, the proposal and both signatures in SwarmState. When the
caller is the User, the member answers the request as the User once the node has
signed, which needs the User's key (`user.adopt`, design D124). Without the key
the request stays open until `user.answer_request` on a node that holds it, and
the call returns the membership that answer signed. Another caller than the
User is never the approval (`TestAdoptByAnotherCallerWaitsForTheUser`).

A claimed node that no member holds is refused by the node itself, as `node
already claimed`: `adopt-claimed-node` pins that.
