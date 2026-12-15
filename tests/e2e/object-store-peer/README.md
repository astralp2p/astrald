# object-store-peer

Story 0007. node2, with its own token, stores a payload in its own
repository. read-remote-peer reads it from node1 next.

- **env** node · **start** `two-nodes` · **saves** `two-nodes-data-peer`
- **driver** `script.py` — `objects.create` on node2, with node2's token.
  node1 holds no credential that writes on node2: StoreObjects admits the
  User and the node itself, and relaying as the User ends for every member, so
  the earlier `objects.create(target=node2)` on node1 as the User is gone.
- **oracle** `verify.py` — node2, queried directly with its own token, must
  contain the object in its `local` repository and return `payload.txt`
  byte for byte.

Its own directory rather than a parameter on `object-store`: one test, one
directory. Its `payload.txt` differs from `object-store`'s on purpose —
object ids are content hashes, so identical payloads would give the two
tests one id and let a local copy satisfy a peer-side check.
