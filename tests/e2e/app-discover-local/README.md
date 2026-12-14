# app-discover-local

A provider app on node1 advertises a private service through services
discovery; a consumer app that asked its host for discovery of it finds the
provider and calls it, and an app without a discovery permit is told the
service is not granted and sees no offering.

- **env** node · **start** claimed node1 (`bootstrap-user-software-key`) ·
  **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers on node1 and serves itself through
     `apps.ServeWith` with its own client: it answers the `echo` op with the
     `msg` it receives and advertises the `echo-local` service, private;
  2. the consumer app registers on node1 and asks its host for a
     `ServiceDiscovery` permit scoped to `echo-local` with
     `apphost.request_contract`; the User answers the request on node1
     (`tests/e2e/internal/provider` `RequestPermits`). Its one-shot discovery
     of `echo-local` finds the provider alone, with a complete initial outcome
     and no `services.not_granted` (`consumer_found_the_provider`);
  3. the consumer calls `echo` on the discovered provider with `msg=hello` and
     receives `hello` (`provider_echoed`); the provider saw the consumer as the
     caller (`provider_saw_the_consumer`);
  4. a stranger app with no discovery permit runs the same one-shot discovery:
     it receives no offering, a complete outcome, and `services.not_granted`
     naming `echo-local` (`stranger_filtered`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

Each app runs on a client of its own: `apps.Serve` and `apps.WithServices`
use process-global defaults, so the provider serves through `apps.ServeWith`
with a registration hook that advertises through its own services client.
The service name is unique to this test, so no other test in the world
observes the provider.

## Why a claimed node and a private provider

`apphost.request_contract` files its request in the swarm state, so a node with
no User refuses it (`ErrNoUser`). node1 is therefore claimed, and the User, as
the only ManageSwarm node's answerer, approves the consumer's request on node1
itself.

On a claimed node every app hosted there is a swarm caller and sees the open
offerings without a permit (`isSwarmCaller`, `mod/services/src/visibility.go`).
The provider is private so that the permit alone decides what an app sees: the
consumer finds it, and the stranger, which holds the same standing but no
permit, sees nothing. The `not_granted` notice is computed from the names asked
for and the caller's permits alone (`notGranted` in the same file), so the
consumer's discovery carrying none, and the stranger's carrying `echo-local`,
is what pairs the two.

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
