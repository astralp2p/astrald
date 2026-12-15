# read-remote-peer

Story 0008. node1, acting as itself, reads over astral an object that
lives on node2.

- **env** node · **start** `two-nodes-data-peer` · **saves** `two-nodes-data-read`
- **driver** `script.py` — `objects.load(target=node2)` on node1.
- **oracle** `verify.py` — two independent loads, node1-routed-to-node2 and
  node2's own `local` repository, must return the same non-empty bytes.

The read is issued with node1's own token: node1 is a swarm member asking
node2 for itself. The User's token on node1 used to reach node2 as a relay for
the User, which ends for every member. An anonymous query carries no network zone
and never routes to the peer.

No `payload.txt` of its own: the peer's copy is the ground truth, and the
object id is a content hash, so a second file would only be a second thing
to keep in sync.
