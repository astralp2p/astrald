# object-store-peer

Story 0007. The User stores a payload **on the peer**, node2, so the object
lands in node2's repository.

- **env** node · **start** `two-nodes` · **saves** `two-nodes-data-peer`
- **driver** `script.py` — node2 mints a User token with its own token, and
  the User runs `objects.create` on node2 directly. No node relays with the
  User as caller, and StoreObjects admits only the User and the node itself,
  so node1 cannot write on node2 over the link.
- **oracle** `verify.py` — node2, queried directly with its own token, must
  contain the object in its `local` repository and return `payload.txt`
  byte for byte.

Its own directory rather than a parameter on `object-store`: one test, one
directory. Its `payload.txt` differs from `object-store`'s on purpose —
object ids are content hashes, so identical payloads would give the two
tests one id and let a local copy satisfy a peer-side check.
