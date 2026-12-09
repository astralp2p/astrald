# expel-push-subject-offline

The User expels node3 on node1 while node3 is down. node1's push of the ban
to node3 fails; node2 pulls the ban from node1's SwarmState; when node3 comes
back it learns its ban and leaves the swarm. An expel of an unreachable node
needs no ExpelRequest.

- **after** `swarm-roster-sync` (node1, node2, node3 in the User's swarm) ·
  **destroys** `true`: a ban cannot be lifted · **restart** `node3`.
- **driver** `script.py`: records node3's restart count.
- **while_down** `while_down.py`: with node3 stopped, the User expels node3
  on node1 (`user.expel`), and the script waits until node2's SwarmState
  holds node1's entry (`lib/swarmstate.py`).
- **oracle** `verify.py`, by its own reads:
  - node3 was restarted exactly once;
  - node1's SwarmState holds exactly one expulsion of node3, issued by the
    User, and node2's SwarmState holds the same entry, read with node2's own
    token through `user.follow_swarm_state`;
  - node3 reads itself `unclaimed` within 60 s of the oracle's start, and its
    log holds `leaving the swarm: this node is expelled` (`leaveSwarm`). The
    ban reaches node3 by the expulsion sync at its first link with a holder;
    node3 pulls no entry from a holder, since a holder refuses a banned
    node's SeeSwarm.

`expel-push-subject` is the same flow with node3 up at the expel.

Design: https://wiki.satforge.dev/doc/expel-through-swarmstate-12-Wlm9X7JYrI
(EXP-1).
