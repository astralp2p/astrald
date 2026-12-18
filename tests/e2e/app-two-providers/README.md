# app-two-providers

Two provider apps, one on node1 and one on node2, offer the same service; an
app on node1 finds both through services discovery with `reach=swarm`, calls
each, and each provider answers its own call alone.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. a provider app registers on node1 and another on node2, each hosted
     there; each serves itself through `apps.ServeWith` with its own
     client, answers the `echo` op with the `msg` it receives, and
     advertises the `echo-pair` service;
  2. the consumer app registers on node1 and asks its host for a
     `DiscoverService` clause scoped to `echo-pair` with
     `apphost.request_contract`; the User answers the request on node1
     (`tests/e2e/internal/provider` `RequestClauses`). `apphost.hosts` on node2
     then names node1 as its host;
  3. the consumer runs a one-shot `services.discover` of `echo-pair` with
     `reach=swarm` and finds exactly the two providers, with a complete
     initial outcome and no `services.not_granted` (`consumer_found_both`);
  4. `apphost.hosts` on node1 names node1 alone as the host of node1's
     provider and node2 alone as the host of node2's provider
     (`node1_knows_both_hosts`);
  5. the consumer calls `echo` once on each discovered provider identity,
     with `msg=hello near` for node1's provider and `msg=hello far` for
     node2's, and each call returns its own message (`each_provider_echoed`);
  6. each provider answered exactly one call: its own message, from the
     consumer (`each_provider_answered_its_own_call`);
  7. a provider app on node1 and one on node2 advertise `echo-pair-private`
     with `open: false`; a second consumer app on node1, with no clause, opens
     a `services.discover` follow of it with `reach=swarm`, and its initial
     attempt shows no provider and lists the service in
     `services.not_granted` (`follow_starts_without_private_providers`);
  8. the control: the User, on node1, runs a one-shot `services.discover` of
     `echo-pair-private` with `reach=swarm` and finds exactly the two private
     providers, with a complete initial outcome
     (`user_sees_both_private_providers`). The driver reads the User's token
     from the `user_token` fact of `bootstrap-user-software-key`;
  9. the second consumer asks its host for a clause scoped to
     `echo-pair-private`, and the follow it holds open shows both private
     providers within 30 s, without a reopen
     (`grant_shows_both_without_reopen`). The node re-checks an open follow
     when the contract of a clause is indexed: node1 evaluates its own
     provider again and restarts the carry to node2.
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

The consumer's discovery is carried to node2 in the consumer's name, and node2
answers it only once it holds the consumer's hosted identity contract, which reaches
node2 by the swarm state sync alone (`mod/user/src/swarm_sync.go`
`followPeer`). Before that the carried discovery comes back incomplete, so the
driver waits, within 30 s, until `apphost.hosts` on node2 names node1 for the
consumer (`tests/e2e/internal/swarm` `AwaitHost`).

A discovery update does not wait for a sibling provider's hosted identity contract: the
contract reaches node1 by the same sync. Until discovery waits for it before
it emits, a call made right after discovery can fail with `route_not_found`,
so the driver polls `apphost.hosts` on node1 until it names each provider's
node, for up to 60 s per provider, and only then calls each provider, exactly
once.

The service name is unique to this test, so no other test in the world
observes the providers.

## Why the User control

`follow_starts_without_private_providers` alone cannot tell a hidden provider
from an absent one: the `not_granted` notice is computed from the names asked
for (`mod/services/src/visibility.go`), not from the providers. The User
control pairs it with a caller that sees what the stranger does not. The User
is a swarm caller and holds `mod.services.discover_service_action` (`mod/user`
authorizers), so it sees private bindings on both nodes without a contract.
The late clause then shows the same two providers to the app, so the step is
the clause's doing.

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
