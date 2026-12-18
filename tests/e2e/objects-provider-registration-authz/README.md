# objects-provider-registration-authz

node1 lets an app register as a finder, describer or searcher when the app is
a local, non-node caller that node1 hosts: the hosted identity role backs the
three register actions, and no contract is asked. An app cannot obtain
StoreObject by request: the request is filed and its approval is refused.

- **roster** node1, node2 · **after** `adopt-node` · **destroys** true ·
  `host_listener`
- **driver** `script.py` runs `driver/` (Go, on `tests/e2e/internal/provider`)
  in `drive` mode:
  1. The User mints two apps on node1 with `apphost.register`, `app` and
     `store`. Neither holds a contract. `store` asks node1 for
     `mod.objects.store_object_action` with `apphost.request_contract`.
     Each app serves `objects.find`, `objects.describe` and `objects.search`
     through `apps.ServeWith` with counting handlers.
  2. Each app calls `objects.register_finder`, `register_describer` and
     `register_searcher` with its own token and a 10 s lease: 6 cells.
  3. node1's own token calls the three ops on node1.
  4. node2's own token calls the three ops on node1, over the link.
  5. The User runs `objects.find`, `objects.describe` and `objects.search` on
     node1 at once, for a run-unique id and word, within 8 s of the first
     lease. The driver reads every app's counter for each op.
- **oracle** `verify.py`:
  - `store`'s request for StoreObject got no contract: the call ended at its
    10 s window with `no power` as the last answer of the approver (the
    driver's `store_refused_no_power` check).
  - Every cell answers a lease of exactly 10 s.
  - node1's own token is refused on each op, with `not permitted` or
    `node identity cannot register as an external discoverer`. The text seen
    is recorded, not pinned.
  - node2's token over the link answers exactly `origin not allowed: network`
    on each op.
  - node1 dialed each cell once.
  - Live, with astral-py: a fresh app with no contract is granted a lease by
    `objects.register_finder`, and node1's own token is refused.
  - `driver verify` reruns the whole matrix with fresh apps.

## Why these texts

The three register ops refuse a network-origin caller before they authorize
(`mod/objects/src/op_register_finder.go`, and the describer and searcher
twins). node2 hosts no identity on node1, so without the origin guard its
reply reads `not permitted`. The exact origin text is what proves the guard
fired.

The authorization runs before the node-identity check. node1 holds the three
register actions itself (`mod/objects` authorizers), so the expected reply is
the self-registration error. The oracle accepts either text.

## Why `store` is refused its request

Every registered action may be a clause, so `apphost.request_contract` files
the request for `mod.objects.store_object_action` and waits. The User's key
node answers it, and the answer is refused with "no power": an action clause
grants nothing at hop > 0 unless a ChainRoot role maps it (`SwarmTrustedMemberRole`
and `vfs.OwnerRole`), and none maps StoreObject at an app, one hop from the
node. The refusal is the approver's, so it surfaces as the last answer when
the request's window ends and not as an immediate refusal. A contract fails the
check, and so does any other last answer. An app keeps its data in its own VFS.

## Lingering state

Every accepted lease is 10 s and the apps exit with the driver, so node1
drops each registration once its lease lapses. The request for StoreObject
stays open in the swarm state until its own timeout and is never approved.
