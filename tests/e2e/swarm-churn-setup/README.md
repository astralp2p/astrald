# swarm-churn-setup

The first step of the F3 churn chain (flow F3 of the E2E tests exhibit,
https://wiki.satforge.dev/doc/e2e-tests-X3LHjItA2b): four siblings each run a
long-lived mesh app, and the apps reach each other on the first attempt once
every node holds each remote app's contract.

- **after** `swarm-four-siblings` · **destroys** `true` — the apps run on
  through the chain, whose steps restart, add and stop nodes ·
  **host_listener** — the mesh apps serve their handlers on the test host.
- **driver** `script.py` — registers one app on each of node1-node4 and
  waits, within 30 s, until every node holds each remote app's hosted
  identity contract (`lib/meshapps.py` `register`, `wait_synced`); then spawns
  the `f3` mesh apps as those apps (`tests/e2e/internal/meshapp` through
  `lib/meshapps.py`: service `f3`, period 1 s, `keep_removed`; each app
  follows `f3` as the User on node1 and calls as itself) and waits up to 60 s
  until all 12 pairs answer; records the `churn_setup` fact (app ids, pids,
  times).
- **oracle** `verify.py` — the 12 pairs answered within 60 s, read again live;
  every pair's first call answered `ok`; every app still runs.

The chain: `swarm-churn-setup` → `swarm-churn-restart` → `swarm-churn-join` →
`swarm-churn-late-app` → `swarm-churn-leave` → `swarm-survives-churn`. Each
step performs one churn event and its oracle judges recovery from the apps'
records. Each step has a 60 s bound.

## Why the driver waits for the contracts

A call routes through the hosted identity contract the consumer's node holds,
which reaches it by the swarm state sync alone (astral-docs
`topics/app-routing.md`, Resolving the host; Reach), and discovery shows a
provider before the consumer's node holds that contract. The request for a
discovery clause that every app made used to hold it back past the sync; no
contract grants an app `DiscoverServiceAction` any more, so the apps follow as
the User and ask for nothing, and a run that spawned them unregistered read
`route_not_found` on 2 of 12 first calls (`node2->node3`, `node2->node4`). The
driver therefore registers the apps and waits for their contracts before it
spawns them, as `swarm-apps-talk` does. The step no longer judges a first call
made before the consumer's node holds the provider's contract.

Spec: `.ai/system/topics/app-routing.md` (Reach).
