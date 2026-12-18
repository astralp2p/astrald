# app-discover-swarm

The User on node1 finds a provider app on node2 through services discovery with
`reach=swarm`, and an app on node1 calls it on node2.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers on node2, which hosts it, and serves itself
     through `apps.ServeWith` with its own client: it answers the `echo` op
     with the `msg` it receives and advertises the `echo-swarm` service;
  2. the consumer app registers on node1; `apphost.hosts` on node2 then names
     node1 as its host;
  3. the User runs a one-shot `services.discover` of `echo-swarm` on node1 with
     `reach=swarm` and finds the provider alone, with a complete initial
     outcome and no `services.not_granted` (`consumer_found_the_provider`);
  4. `apphost.hosts` on node1 names node2 alone as the provider's host
     (`node1_knows_the_host`);
  5. the consumer app calls `echo` once on the discovered provider identity with
     `msg=hello` and receives `hello` from node2 (`provider_echoed`); the
     provider saw the consumer as the caller (`provider_saw_the_consumer`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

## Why the User discovers and an app calls

A contract no longer grants an app `DiscoverServiceAction`: only the User and a
swarm manager hold it, and the manager role roots nothing at hops > 0
(`mod/user/src/authorizers.go`, `mod/services/src/authorizers.go`). The test no
longer exercises a discovery clause granted to an app; `app-discover-local` and
`app-discover-follow` lost the same capability. The User cannot call the
provider itself: node2 refuses a relay for a caller that no hosting contract
names ("no hosting contract permits it"), so an app on node1 makes the call.

The discovery is carried to node2 in the User's name, which node2 answers at
once. The consumer app's call is relayed only once node2 holds the consumer's
hosted identity contract, which reaches node2 by the swarm state sync alone
(`mod/user/src/swarm_sync.go` `followPeer`), so the driver waits, within 30 s,
until `apphost.hosts` on node2 names node1 for the consumer
(`tests/e2e/internal/swarm` `AwaitHost`).

A discovery update does not wait for the provider's hosted identity contract:
the contract reaches node1 by the same sync. Until discovery waits for it before
it emits, a call made right after discovery can fail with `route_not_found`, so
the driver polls `apphost.hosts` on node1 until it names node2, for up to 60 s,
and only then calls, exactly once.

`services-app-call` covers the same route with one process-global app and a
call it retries for 15 s; here each app runs on a client of its own through
`apps.ServeWith`, and the call is made once, after `apphost.hosts` names the
host. The service name is unique to this test, so no other test in the world
observes the provider.

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
