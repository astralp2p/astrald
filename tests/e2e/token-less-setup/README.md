# token-less-setup — a session without a token sets up a node and nothing else

A session without a token is confined to the gate's `tokenless` list, here the
E2E list (`tests/lib/nodeconfig.py`). Before the claim it previews and claims
the node, or joins a swarm from the new node; after the claim it reaches the
`tokenless` ops only.

- **env** node · **start** `null` · **saves** —
- **driver** `script.py` — on `claimer`, with no token: the step-by-step setup
  ops and `user.info`, then `user.derive_identity -generate`, then `user.bootstrap` with the returned words; authenticate with
  the token the claim returned; probe the claimed node with ops on and off the
  claimed list; register an app and list tokens with it; ask `apphost.whoami`
  with the app token and no caller. On `joiner`, after both nodes learn each other's endpoint: with no
  token, `user.join -node <claimer>` while the User answers the request on
  claimer (`user.answer_request`, with the token the claim returned), then
  `user.info` and a second `user.join`; with joiner's token, a third
  `user.join`. Record what came back.
- **oracle** `verify.py` — the unclaimed node refused every step-by-step op
  with `denied` and answered `user.info` with state `fresh`, the previewed
  identity is the claimed one, the
  token authenticates as the User, the claimed node answers `user.info`,
  `apphost.register` and `user.derive_identity` and refuses the rest with
  `denied`, the registered
  app is refused `apphost.list_tokens`, an empty caller from the app's session
  reads as the app, and `joiner` holds a contract issued by the User or by claimer, the carrier,
  which issues a join for the member role alone and holds the User's membership
  of it (`proposeJoin`, `mod/user/src/join_filing.go`); after which a
  join with or without a token answers `node already claimed`.

## What this proves that the unit tests do not

The unit tests hold each op and the gate with stand-ins. This drives a real
apphost session that presents no token through the gate to the ops, a real
token minted by `user.bootstrap`, and a real `user.join`: the request over a
link, the joiner's signature on the membership the carrier proposes, the User's
answer on the carrier, and the claim of the joining node from the membership
handed over.

## Why its own nodes

The env-node chain cannot return node1 to unclaimed. `claimer` and `joiner`
are fresh daemons of their own, so the test starts at `null` and leaves the
chain's nodes untouched.

## Why the endpoints are added with node tokens

Loopback has no discovery, so each node learns the other's endpoint with
`nodes.add_endpoint`. That op is off the `tokenless` list; the plumbing runs
with each node's token, and every step under test runs without one.
