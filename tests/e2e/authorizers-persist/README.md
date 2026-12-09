# authorizers-persist

node1 keeps the external authorizer assignments it records across a restart.

- **env** node · **start** `bootstrap-user-software-key`'s world · **saves** — ·
  **restart** `node1`
- **driver** `script.py` — as node1's own token, sets an action-wide and an
  actor-specific `mod.auth.see_objects_action` authorizer with
  `auth.set_authorizer`. Both name an authority no node serves, since nothing
  asks a question: an authority is resolved when it is first asked, not when
  it is set. A failed set removes what was set.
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

The assignments are the only coverage of authorizer persistence. `policy-delegate`
held them beside the app registration policy it drove; the policy stops being
asked when the registration moves to the swarm state, and the persistence
check must outlive it.

The test runs where `policy-delegate` does, before `adopt-node` in `main.suite`,
so the restart never drops a link another test stands on.
