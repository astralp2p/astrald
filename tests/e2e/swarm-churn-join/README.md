# swarm-churn-join

The F3 chain's join step: node5 joins the swarm with its own `f3` mesh app,
and within 60 s every pair of the five apps answers, each first call to and
from node5's app on the first attempt once the app contracts have synced.

- **after** `swarm-churn-restart` · **destroys** `true` — node5 joins the
  swarm · **host_listener** — node5's mesh app serves on the test host.
- **driver** `script.py` — node1 and node5 learn each other's endpoint, node5
  calls `user.join` through node1 and the User answers on node1
  (`lib.swarm.admit`), the driver registers node5's app and waits, within
  30 s, until node5 holds the hosted identity contract of every member's `f3`
  app and every member holds node5's app's (`lib/meshapps.py` `register`,
  `wait_synced`), spawns node5's app as the registered app and waits up to
  60 s from the join until all 20 pairs answer (`churn_join`; its
  `adopted_at` is the time of the join, a key `swarm-survives-churn` reads).
- **oracle** `verify.py` — every node held every other node's app's contract
  before the spawn; the 20 pairs answered within 60 s of the join, read again
  live; every first call to and from node5's app answered `ok`; every app
  runs.

node2-node4 never learn node5's endpoint from the driver: the swarm carries it
(as in `swarm-four-siblings`).

## Why the driver waits for the contracts

A call routes through the hosted identity contract the consumer's node holds,
which reaches it by the swarm state sync alone, and discovery shows a provider
before the consumer's node holds that contract. The request for a discovery
clause that node5's app made used to hold it back past the sync; no contract
grants an app `DiscoverServiceAction` any more, so the app follows as the User
and asks for nothing. The driver therefore registers node5's app and waits for
the contracts in both directions before it spawns it, as `swarm-churn-setup`
does. The step still judges that node5 learns the swarm's app contracts and the
members learn node5's app's, within the 60 s bound, and no longer a first call
made before that sync.

Spec: `.ai/system/protocols/services/ops/services.discover.md` (Following: a
joining node contributes), `.ai/system/topics/app-routing.md` (Reach). Bound:
D11, 60 s per churn step. Tickets: https://wiki.satforge.dev/doc/0wW504QDxy,
https://wiki.satforge.dev/doc/uFXXIZXfad
