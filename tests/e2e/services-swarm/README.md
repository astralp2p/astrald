# services-swarm

An app on node1 discovers services on node1 and, with `reach=swarm`, on node2,
which evaluates its providers for the app.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go)
  in `drive` mode. The app registers on node1 with no discovery permission, and
  the driver waits until `apphost.hosts` on node2 names node1 for it. The
  steps: node2's private member provider kept from the app, node2's evaluation
  of the app, the same discovery from the User finding it (the control), local
  reach, a two-service binding, a swarm follow of both nodes' providers by the
  User, Change, node2's provider's loss and return on the open follow, a silent
  provider's incomplete outcome, and an unregistered service's bare `eos`.
- **oracle** `verify.py` — every step held, plus one independent swarm round
  trip with fresh identities (`driver verify`): an app registered on node1
  finds node2's open provider of `oracle-check` from node1 with `reach=swarm`
  alone, and node2's provider evaluates the app.

## What the app sees

No contract grants an app `DiscoverServiceAction` any more: only the User and a
swarm manager hold it (`mod/user/src/authorizers.go`,
`mod/services/src/authorizers.go`), and `apphost.request_contract` for a
discovery clause ends "no power". The app is hosted on node1, so it is a swarm
caller and sees open offerings, and nothing private.

`swarm_hides_private_from_app`: node1's open `player` is found, and node2's
private `player` stays hidden with `player` read as not granted. Hidden is not
absent, so the control follows it: `user_sees_private_player` runs the same
swarm discovery as the User, with the `user_token` fact of
`bootstrap-user-software-key`, and finds node1's `player` and node2's private
one. The User is a swarm caller and holds
`mod.services.discover_service_action` (`mod/user` authorizers). node1 carries
the User's swarm discovery in node1's own name, as no node relays as the User
(`mod/services/src/swarm.go` `carryOnce`), so node2's provider evaluates node1
for the control. `member_evaluates_the_app` therefore runs before the control:
it judges that node2's provider evaluated the app and never node1.

The follow `swarm_follow_initial` is the User's: it holds three offerings,
node2's private `player` among them, and `member_provider_loss_removes` and
`member_provider_returns` follow node2's `player` as its binding closes and
opens again. The silent provider and the unregistered service are the app's
again.

No longer tested: a discovery clause scoped to node1 alone, and widened to
every node by a second request (`swarm_one_shot_complete`), which showed the app
node2's private provider. No contract can grant an app that clause.

The flow is in Go because astral-py still speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
