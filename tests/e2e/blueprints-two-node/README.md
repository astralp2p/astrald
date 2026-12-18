# blueprints-two-node

A type no SDK shipped is registered on node1, and an object of it crosses to a
reader through node2 — but only once that reader has learned the schema.

- **env** node · **start** `two-nodes` · **saves** — · **destroys** `true`:
  the reader's chain stays in every set, and its host link (node1 → node2,
  the object reads at delegation 1) gives node2 itself the object reads on
  node1, which `swarm-authz-matrix` refuses a Member.
- **driver** `script.py` — register a blueprint on node1, store one object of
  that type, and touch node2 not at all. The first registration tolerates an
  already-registered type so a reused world (`--keep`, `--target stage:`) does
  not report its own history as a flow failure.
- **oracle** `verify.py` — fail to read it through node2, learn the schema
  from node1, read it again through node2, and check the field values.

`objects.register_blueprint` adds a runtime type schema to a node and
`objects.get_blueprint` reads one back. The whole point is that a type the SDK
was never built against can still travel; nothing exercised it.

## The negative is the oracle's own state, not an inherited claim

The oracle is a fresh process, so its blueprint registry holds only what the
SDK ships and this type is not among them. It reads the object and fails, learns
the schema, reads the same object again and succeeds — one process, one
difference. A test that took the driver's word for the first half would be
asserting the thing it is supposed to be measuring.

## What actually needs the schema

Not the node in the middle. node2's registry is checked before and after and
does not hold the type either time, while the object crosses and decodes
anyway.

This corrects the assumption the test document started from. node2 forwards
the query and carries the answer back as opaque bytes — `mod/nodes` selects a
link by target and pushes the response payload through untouched, and the
decode that needs the schema happens on node1, in `Module.Load`. So a node in
the middle never needs a schema for traffic passing through, and the thing
that must learn it is whoever decodes — here, the oracle process. The two-node
shape still earns its place: it is what makes the object's crossing a real one
rather than a local read, and it is what proves nothing replicates a blueprint
between nodes.

## Why the schema comes from node1 directly

Changed assertion: the oracle used to mint a User token on node2 and pull the
schema across the link with `objects.learn(target=node1)` as the User, which
node1 admitted as a swarm node relaying for the User. Relaying as the User ends
for every member, and a query that rides that path is then rejected before any
op answers. Nothing else reads a blueprint on node1 over the link:
`mod.objects.read_blueprint_action` admits the User, the node itself and an app
it hosts, and adopt-node makes node2 a Member. So the oracle learns the schema
from node1 as the User there. The negative, the shape check, the decode and
node2 never holding the type are unchanged; the one step that no longer happens
is the schema crossing the link.

## Why an app of node2 reads the object

A Member reads no object of a sibling as itself: `objects.load` asks
`mod.objects.read_object_action`, which node1 grants the User, itself and a
trusted member or manager sibling. The reader is therefore an app of node2 that
holds the object reads through the chain node1 → node2 → app: it asks node2 with
`apphost.request_contract` and the User approves on node1 (`lib/clauses.py`
`object_reader`, as in `app-chain-reach`). Its query still crosses the link from
node2 to node1, so the object still crosses.

## Settled while writing this

Registering a name twice is **refused**, not silently replaced —
`objects.register_blueprint: input 0: blueprint already registered`. The
document listed that as an open question. The check keys on the name before
any comparison of shape, so this is the general case and not just the
identical one; a registry that took the second definition would let any caller
redefine a live type's wire shape.

Worth knowing when reading that as a guarantee: astral-go's own comment treats
the same behaviour as a wart — "duplicate Register of an identical blueprint
fails instead of being idempotent" — and `blueprint_sync` treats
`ErrAlreadyRegistered` as success. The refusal is real; whether it is a
security property or an inconvenience is not this test's to settle.

Two questions the document raised remain open, both out of this test's start
state: whether a registration survives a restart (`env = "node"` restarts a node
only between driver and oracle, through the manifest's `restart` key — see
*Survive a node restart with state intact*), and whether the
unauthenticated squat deserves a test that passes today and fails when an
authorization hook lands.

## Shape

Two fields, `Label` (`string16`) and `Serial` (`uint64`), because one field
decodes correctly by luck more often than two do. The oracle checks the learned
schema's field names and primitive types before trusting the decode, so a node
that answered a plausible but wrong schema fails on the shape rather than on a
mangled value.
