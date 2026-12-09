# expel-push-subject

The User expels node3 on node1. The ban travels through SwarmState: node1
adds it to its set and pushes it to node3 alone, node2 pulls it from node1's
set, and node3 learns it and leaves the swarm.

- **after** `swarm-roster-sync` (node1, node2, node3 in the User's swarm) ·
  **destroys** `true`: a ban cannot be lifted.
- **driver** `script.py`: the User expels node3 on node1 (`user.expel`).
- **oracle** `verify.py`, by its own reads:
  - node1's SwarmState holds exactly one expulsion of node3, issued by the
    User (`mod/user/src/expel.go` `Expel`);
  - node2's SwarmState holds the same entry within 30 s, read with node2's
    own token through `user.follow_swarm_state` and
    `user.read_swarm_state_entry` (`lib/swarmstate.py`). node1 pushes the ban
    to node3 alone, and node2's receiver keeps a pushed ban out of its
    SwarmState, so the entry reached node2 by the SwarmState sync;
  - node3 reads itself `unclaimed` within 30 s, and its log holds `leaving
    the swarm: this node is expelled` (`leaveSwarm`).

`expel-push-subject-offline` is the same flow with node3 down at the expel.

Design: https://wiki.satforge.dev/doc/expel-through-swarmstate-12-Wlm9X7JYrI
(EXP-1).
