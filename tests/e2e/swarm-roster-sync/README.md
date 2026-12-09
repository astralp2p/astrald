# swarm-roster-sync

A third node joins a two-node swarm through node1, where the User answers, and
the swarm, not the driver, tells the second node about it.

- **after** `adopt-node` (node1 and node2 in the User's swarm) ·
  **destroys** `true` — the swarm others rely on now holds node3.
- **driver** `script.py` — node1 and node3 learn each other's endpoint,
  node2 learns nothing; node3 joins through node1 and the User answers the
  join request on node1 (`lib/swarm.py` `admit`).
- **oracle** `verify.py` — within 30 s: node2's SwarmState (read with
  `user.follow_swarm_state`, `lib/joinreq.py`) holds the User's membership of
  node3, node2's `user.swarm_status` lists node3 as linked and node2's
  `nodes.links` holds a link to node3; node3's `user.info` names the User;
  node3's SwarmState holds the User's memberships of node1 and node2 and its
  `user.swarm_status` lists them as linked.

Since node2 was never told node3's endpoint, a link from node2 to node3 is
the evidence that the swarm reached a sibling and carried node3's endpoint
with it (astral-docs `user-and-swarm.md`, Swarm). Live, node2 linked node3
within 0.5–1 s.
