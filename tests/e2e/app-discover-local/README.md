# app-discover-local

A provider app on node1 advertises a private service through services
discovery; the User, who holds discovery of every service, finds the provider
and calls it, and an app, which no contract can grant discovery, is told the
service is not granted and sees no offering.

- **env** node · **start** claimed node1 (`bootstrap-user-software-key`) ·
  **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's pinned
  astral-go) in `drive` mode:
  1. the provider app registers on node1 and serves itself through
     `apps.ServeWith` with its own client: it answers the `echo` op with the
     `msg` it receives and advertises the `echo-local` service, private;
  2. the consumer is the User, answering on node1 with the User's token. Its
     one-shot discovery of `echo-local` finds the provider alone, with a
     complete initial outcome and no `services.not_granted`
     (`consumer_found_the_provider`);
  3. the User calls `echo` on the discovered provider with `msg=hello` and
     receives `hello` (`provider_echoed`); the provider saw the User as the
     caller (`provider_saw_the_consumer`);
  4. a stranger app with no discovery clause runs the same one-shot discovery:
     it receives no offering, a complete outcome, and `services.not_granted`
     naming `echo-local` (`stranger_filtered`).
- **oracle** `verify.py` — every step held, plus the whole story again with
  fresh identities (`driver verify`).

Each app runs on a client of its own: `apps.Serve` and `apps.WithServices`
use process-global defaults, so the provider serves through `apps.ServeWith`
with a registration hook that advertises through its own services client.
The service name is unique to this test, so no other test in the world
observes the provider.

## Why the User, and a private provider

A contract no longer grants an app or a node `DiscoverServiceAction`: only a
role that roots at hops > 0 grants through a contract, and the swarm manager
role that holds discovery roots nothing. Of the callers on node1 only the User
is permitted a private service (`isUser` for `DiscoverServiceAction` in
`mod/user/src/authorizers.go`), so the User is the consumer. The test no longer
exercises a discovery clause granted to an app; `app-discover-follow` and
`app-discover-swarm` lost the same capability.

On a claimed node every app hosted there is a swarm caller and sees the open
offerings without a clause (`isSwarmCaller`, `mod/services/src/visibility.go`).
The provider is private so that the permission alone decides what a caller
sees: the User finds it, and the stranger, which holds the same standing but no
permission, sees nothing. The `not_granted` notice is computed from the names
asked for and the caller's permission alone (`notGranted` in the same file).

The flow is in Go because astral-py speaks the pre-v1 Services wire.
Spec: `.ai/system/protocols/services/ops/services.discover.md`.
