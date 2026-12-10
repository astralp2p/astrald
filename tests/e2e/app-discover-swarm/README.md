# app-discover-swarm

An app on node1 finds a provider app on node2 through services discovery with
`reach=swarm` and calls it on node2.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers on node2 with ServeApps and serves itself
     through `apps.ServeWith` with its own client: it answers the `echo` op
     with the `msg` it receives and advertises the `echo-swarm` service;
  2. the consumer app registers on node1, and `apphost.hosts` on node2
     names node1 as its host;
  3. the consumer runs a one-shot `services.discover` of `echo-swarm` with
     `reach=swarm` and finds the provider alone, with a complete initial
     outcome (`consumer_found_the_provider`);
  4. `apphost.hosts` on node1 names node2 alone as the provider's host
     (`node1_knows_the_host`);
  5. the consumer calls `echo` once on the discovered provider identity with
     `msg=hello` and receives `hello` from node2 (`provider_echoed`); the
     provider saw the consumer as the caller (`provider_saw_the_consumer`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

The consumer's discovery is carried to node2 in the consumer's name, and node2
answers it only once it holds the consumer's relay contract, which reaches
node2 by the swarm state sync alone (`mod/user/src/swarm_sync.go`
`followPeer`). Before that the carried discovery comes back incomplete, so the
driver waits, within 30 s, until `apphost.hosts` on node2 names node1 for the
consumer (`tests/e2e/internal/swarm` `AwaitHost`).

A discovery update does not wait for the provider's relay contract: the
contract reaches node1 by the same sync. Until discovery waits for it before
it emits, a call made right after discovery can fail with `route_not_found`,
so the driver polls `apphost.hosts` on node1 until it names node2, for up to
60 s, and only then calls, exactly once.

`services-app-call` covers the same route with one process-global app and a
call it retries for 15 s; here each app runs on a client of its own through
`apps.ServeWith`, and the call is made once, after `apphost.hosts` names the
host. The service name is unique to this test, so no other test in the world
observes the provider.

The consumer holds no discovery permit: `apphost.register` asks for none, and
the permit steps wait for E2E-RESTORE. The consumer finds the
provider because it is an app hosted on a swarm node and the provider's
binding is open (`isSwarmCaller`, `mod/services/src/visibility.go`).

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
