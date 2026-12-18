# swarm-roster-sync

A third node joins a two-node swarm through node1, which answers, and the
swarm, not the driver, tells the second node about it.

- **after** `adopt-node` (node1 and node2 in the User's swarm) ·
  **destroys** `true` — the swarm others rely on now holds node3.
- **driver** `script.py` — node1 and node3 learn each other's endpoint,
  node2 learns nothing; node3 joins through node1 and node1 answers the
  join request with its node key (`lib/swarm.py` `admit`): node1 holds the
  manager role from `user.bootstrap`, so it issues the membership of a join
  for no power itself (`proposeJoin`, `mod/user/src/join_filing.go`).
- **oracle** `verify.py` — within 30 s: node2's SwarmState (read with
  `user.follow_swarm_state`, `lib/joinreq.py`) holds node1's membership of
  node3, node2's `user.swarm_status` lists node3 as linked and node2's
  `nodes.links` holds a link to node3; node3's `user.info` names node1 as
  its contract's issuer; node3's SwarmState holds the memberships of node1
  (the User's) and node2 (node1's) and its `user.swarm_status` lists them as
  linked.

Since node2 was never told node3's endpoint, a link from node2 to node3 is
the evidence that the swarm reached a sibling and carried node3's endpoint
with it (astral-docs `user-and-swarm.md`, Swarm). Live, node2 linked node3
within 0.5–1 s.
