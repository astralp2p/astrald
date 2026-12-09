# swarm-state-sync

node1 files a request to expel a throwaway identity while node3 is down, and
node3 finds the entry in its SwarmState when it comes back. Nobody answers the
request and nothing pushes it: SwarmState sync is the only path to node3.

- **after** `swarm-roster-sync` (node1, node2, node3 in the User's swarm) ·
  **destroys** `true`: a restart replaces node3's process · **restart**
  `node3`.
- **driver** `script.py`: records node3's restart count and the throwaway
  subject, the identity of the secp256k1 private key 1, which no node runs
  under.
- **while_down** `while_down.py`: with node3 stopped, node1 calls
  `user.file_expel_request` for the subject with its own token, waits until
  its SwarmState holds the request, and ends the call. The request stays in
  the set, open (`lib/swarmstate.py`).
- **oracle** `verify.py`, by its own reads:
  - node3 was restarted exactly once;
  - within 60 s of the oracle's start node1, node2 and node3 each hold one
    expel request filed by node1 for the subject, read with the node's own
    token through `user.follow_swarm_state` and `user.read_swarm_state_entry`
    (`lib/jsonops.py`, `lib/swarmstate.py`), and the three hold the same
    entry.

`expel-push-subject-offline` is the same flow for a ban: there node1's hook
pushes the ban to its subject at the first link, so it does not show that
SwarmState carries an entry to a node that was down.

Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
(E2E-SYNC).
