# services-swarm

An app on node1 discovers services on node1 and, with `reach=swarm`, on node2,
which evaluates its providers for the app.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go)
  in `drive` mode. The app registers on node1. The
  steps: node2's private member provider kept from the app, node2's
  evaluation of the app, the same discovery from the User finding it (the
  control), local reach, a two-service binding, a swarm follow of
  node1's providers, Change, a silent provider's incomplete outcome, and an
  unregistered service's bare `eos`.
- **oracle** `verify.py` — every step held, plus one independent swarm round
  trip with fresh identities (`driver verify`): an app registered on node1
  finds node2's open provider from node1
  with `reach=swarm` alone, and node2's provider evaluates the app.

## What it does not judge

The app holds no discovery permit: `apphost.register` asks for none, and the
permit steps wait for E2E-RESTORE. The app sees node1's
providers and the oracle's provider on node2 because it is an app on a swarm
node and those bindings are open. node2's `player` is private, so the app
never sees it, and the driver no longer widens the app's scope to it. These
steps are therefore not judged:

- `swarm_one_shot_complete`: with the scope widened to `player`, `wallet`,
  `slow` and `none` on any node, a one-shot swarm discovery of `player` finds
  node1's provider and node2's private one;
- `member_provider_loss_removes`: the follow removes node2's private `player`
  when its binding closes;
- `member_provider_returns`: the follow shows it again when node2 advertises
  it again.

The three steps above need a scope that changes after registration, and
wait for E2E-RESTORE, where `request_contract` writes it.

`swarm_follow_initial` now holds node1's two offerings alone, without node2's
private `player`.

`swarm_hides_private_from_app` holds without any permit: an app that registers
with none still sees node1's `player` alone and `player` not granted on node2.
The step checks only that node2's private provider stays hidden from an app
without a working permit; it does not judge the permit's node-scoped rule
(`Nodes` = node1). Hidden is not absent, so the control follows it:
`user_sees_private_player` runs the same swarm discovery as the User, with the
`user_token` fact of `bootstrap-user-software-key`, and finds node1's `player`
and node2's private one. The User is a swarm caller and
`AuthorizeServiceDiscovery` returns true for it. node1 carries the User's
swarm discovery in node1's own name, as no node relays as the User
(`mod/services/src/swarm.go` `carryOnce`), so node2's provider evaluates
node1 for the control. `member_evaluates_the_app` therefore runs before the
control: it judges that node2's provider evaluated the app and never node1.
The control also gives
`swarm_follow_initial` its meaning: node2's private provider is advertised and
reaches node1 earlier in the same run, so the follow's two offerings omit it
because it is hidden, not because it never arrived.

The flow is in Go because astral-py still speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
