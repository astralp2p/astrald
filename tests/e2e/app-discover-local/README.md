# app-discover-local

A provider app on node1 advertises a service through services discovery; an
app without a discovery permit sees no offering of it.

- **env** node · **start** fresh node1 · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers with ServeApps and serves itself through
     `apps.ServeWith` with its own client: it answers the `echo` op with the
     `msg` it receives and advertises the `echo-local` service;
  2. the consumer app registers with a discovery permit for `echo-local` in
     its contract (`ContractPermits`) and runs a one-shot `services.discover`
     of `echo-local` on node1; the driver logs what the consumer found and
     does not judge it;
  3. a stranger app with no discovery permit runs the same discovery. node1
     has no swarm, so the stranger is no swarm caller: it receives no
     offering, a complete outcome, and `services.not_granted` naming
     `echo-local` (`stranger_filtered`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

Each app runs on a client of its own: `apps.Serve` and `apps.WithServices`
use process-global defaults, so the provider serves through `apps.ServeWith`
with a registration hook that advertises through its own services client.
The service name is unique to this test, so no other test in the world
observes the provider.

## What it does not judge

The consumer's discovery permit authorizes nothing: `apphost.register` signs
it into the node→app contract, and the authorization walk then reaches the
node, which `AuthorizeServiceDiscovery` refuses
(`mod/user/src/authorize_service_discovery.go`). node1 has no swarm, so the
consumer is no swarm caller either, and it sees no offering. These steps are
therefore not judged:

- `consumer_found_the_provider`: the consumer's one-shot discovery finds the
  provider alone, with a complete initial outcome;
- `provider_echoed`: the consumer calls `echo` on the discovered provider
  with `msg=hello` and receives `hello`;
- `provider_saw_the_consumer`: the provider saw the consumer as the caller.

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
