# app-register-unclaimed

An unclaimed node has no SwarmState that admits a registration request, so it
registers an app with no request, and only while `register_self_approve` is on.
With the switch off, a released node's default, the node declines and names
the switch.

- **env** node · **start** `null` · **saves** — · a guard: it destroys nothing.
- **config** `selfapprove-on` sets `apphost.register_self_approve` on, as
  the harness does for every node (`lib/nodeconfig.py`); `selfapprove-off`
  turns it off, as a released node runs.
- **driver** `script.py` — with no token, registers an app on each node
  through `lib/registration.py`, and records the token or the node's refusal.
- **oracle** `verify.py` — `selfapprove-on` answered a token that
  authenticates as its app and lists it; `selfapprove-off` refused with exactly
  `registration declined: this node is unclaimed and register_self_approve is
  off`, refuses the oracle's own registration with the same text, and lists no
  new token; both nodes still read `fresh`.

## Why the exact text

A timeout, a lost route or a codec failure also leaves the caller with no
token. Only the node's own reason says the switch decided.

## Why its own nodes

The switch is a node's config, and the config follows the world. The two
roster names are this test's alone, so their overrides join w0 without
forking it, and no other node of w0 starts with the switch off because of this
test.
