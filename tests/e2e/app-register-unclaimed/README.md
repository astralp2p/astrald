# app-register-unclaimed

An unclaimed node has no SwarmState that admits a registration request, so it
registers an app with no request, and only while `register_self_approve` is on
(held decisions S2 and S7). With the switch in its default state, off, the node
declines and names the switch.

- **env** node · **start** `null` · **saves** — · a guard: it destroys nothing.
- **config** `selfapprove-on` turns `apphost.register_self_approve` on;
  `selfapprove-off` keeps the harness's config, which leaves it off as a
  released node does (`lib/nodeconfig.py`).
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
roster names are this test's alone, so `selfapprove-on`'s override joins w0
without forking it, and no other node of w0 starts with the switch on because
of this test.
