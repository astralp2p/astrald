# authorizers-persist

node1 keeps the external authorizer assignments it records across a restart.

- **env** node · **start** `bootstrap-user-software-key`'s world · **saves** — ·
  **restart** `node1`
- **driver** `script.py` — as node1's own token, sets an action-wide and an
  actor-specific `test.authorizers_persist_action` authorizer with
  `auth.set_authorizer`; no module and no app defines that action, so the
  assignments decide nothing node1 asks while they stand. Both name an
  authority no node serves, since nothing asks a question: an authority is
  resolved when it is first asked, not when it is set. A failed set removes
  what was set.
- **restart** — the runner restarts node1 between driver and oracle
  (`test.toml` `restart`); session.json counts it in `nodes.node1.restarts`.
- **oracle** `verify.py` — node1 restarted once since the driver ran;
  `auth.list_authorizers` lists the action-wide and the actor-specific
  assignment with the driver's endpoint and no other for that action; removing
  the actor-specific one leaves the action-wide one, and removing that leaves
  none.

## Why the same endpoint for both

The oracle reads the endpoint back from each assignment. A restart that kept
the action-wide assignment and lost the actor's, or replaced one by the other,
fails on the actor.

## Why it is its own test

The assignments are the only coverage of authorizer persistence. They were
once checked beside the app registration policy, which `apphost.register` no
longer asks; the persistence check outlives that policy.

The test runs before `adopt-node` in `main.suite`, so the restart never drops
a link another test stands on.
