# app-discover-local

A provider app on node1 advertises a service through services discovery; an
app without a discovery permit is told the service is not granted and sees no
offering.

- **env** node · **start** fresh node1 · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers with ServeApps and serves itself through
     `apps.ServeWith` with its own client: it answers the `echo` op with the
     `msg` it receives and advertises the `echo-local` service;
  2. a stranger app with no discovery permit runs a one-shot discovery of
     `echo-local` on node1. node1 has no swarm, so the stranger is no swarm
     caller: it receives no offering, a complete outcome, and
     `services.not_granted` naming `echo-local` (`stranger_filtered`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

Each app runs on a client of its own: `apps.Serve` and `apps.WithServices`
use process-global defaults, so the provider serves through `apps.ServeWith`
with a registration hook that advertises through its own services client.
The service name is unique to this test, so no other test in the world
observes the provider.

## What it does not judge

`stranger_filtered` has no positive control. The `not_granted` notice is
computed from the names asked for and the caller's permits alone
(`notGranted` in `mod/services/src/visibility.go`), not from whether a
provider exists. node1 is unclaimed, so it has no User and no swarm, and
nothing on master lets any caller see the provider. The step therefore holds
with the provider absent: it proves the notice and the empty, complete
outcome, not that an existing offering is hidden. `services-swarm` and
`app-two-providers` pair the same kind of check with a User control, which
needs a claimed node.

These steps are lost, and wait for E2E-RESTORE: a consumer app that
`request_contract` grants discovery of `echo-local` gets them back.

- `consumer_found_the_provider`: the consumer's one-shot discovery finds the
  provider alone, with a complete initial outcome;
- `provider_echoed`: the consumer calls `echo` on the discovered provider
  with `msg=hello` and receives `hello`;
- `provider_saw_the_consumer`: the provider saw the consumer as the caller.

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
