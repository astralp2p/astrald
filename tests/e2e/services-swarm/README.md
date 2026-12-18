# services-swarm

An app on node1 discovers services on node1 and, with `reach=swarm`, on node2,
which evaluates its providers for the app.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go)
  in `drive` mode. The app registers on node1 and asks its host for a
  `DiscoverService` clause for `player` and `wallet` on node1 alone with
  `apphost.request_contract`; the User answers on node1
  (`tests/e2e/internal/provider` `RequestClauses`). The steps: node2's private
  member provider kept from the app, node2's evaluation of the app, the same
  discovery from the User finding it (the control), local reach, a two-service
  binding, the clause widening to `player`, `wallet`, `slow` and `none` on any
  node with a second request, node2's private provider then found, a swarm
  follow of both nodes' providers, Change, node2's provider's loss and return
  on the open follow, a silent provider's incomplete outcome, and an
  unregistered service's bare `eos`.
- **oracle** `verify.py` — every step held, plus one independent swarm round
  trip with fresh identities (`driver verify`): an app registered on node1
  that asked its host for discovery of `oracle-check` finds node2's open
  provider from node1 with `reach=swarm` alone, with no `services.not_granted`,
  and node2's provider evaluates the app.

## What the clause decides

`swarm_hides_private_from_app` is the node-scoped rule: the app's first clause
names node1, so node1's `player` is found, and node2's private `player` stays
hidden with `player` read as not granted. Hidden is not absent, so the control
follows it: `user_sees_private_player` runs the same swarm discovery as the
User, with the `user_token` fact of `bootstrap-user-software-key`, and finds
node1's `player` and node2's private one. The User is a swarm caller and holds
`mod.services.discover_service_action` (`mod/user` authorizers). node1 carries
the User's swarm discovery in node1's own name, as no node relays as the User
(`mod/services/src/swarm.go` `carryOnce`), so node2's provider evaluates node1
for the control. `member_evaluates_the_app` therefore runs before the control:
it judges that node2's provider evaluated the app and never node1.

The second request widens the scope without a new app. `swarm_one_shot_complete`
waits up to 30 s for the swarm state sync to deliver the widened clause's
contracts to node2, then finds node1's provider and node2's private one. The
follow `swarm_follow_initial` holds three offerings, node2's private `player`
among them, which is hidden from the app until the second request and reaches
node1 earlier in the same run; `member_provider_loss_removes` and
`member_provider_returns` follow node2's `player` as its binding closes and
opens again.

The flow is in Go because astral-py still speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
