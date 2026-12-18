# swarm-churn-late-app

The F3 chain's late-app step: an app registers on node1 while node2 is down,
and once node2 returns it receives the late app's contract through the swarm,
and node2's app reaches the late app; every pair of the six apps answers again
within 60 s.

- **after** `swarm-churn-join` · **restart** `["node2"]` · **destroys**
  `true` — node2 restarts and a sixth app joins · **host_listener** — the
  late app serves on the test host.
- **driver** `script.py` — records the restart counts and its own end time
  (`churn_late_app`).
- **while_down** `while_down.py` — while node2 is down, spawns the `f3-late`
  mesh app on node1 (service `f3`), waits until it registered and
  advertised, then 12 s more, so node2 returns long after the registration.
- **oracle** `verify.py` — node2 restarted once and the others not; from the
  oracle's start, within 30 s, `apphost.hosts` on node2 names node1 for the
  late app (`lib/swarm.py` `await_host`), and within 60 s every pair of the six
  apps answers; node2's app's first call to the late app that started after
  node2 named its host answered `ok`; every app runs. It prints the recovery
  time.

## Why the oracle judges the first call after the contract

The mesh apps follow as the User on node1 (`lib/meshapps.py` `spawn`): no
contract grants an app `DiscoverServiceAction` any more. node2's app's follow
therefore reports the late app while node2 is down, and its first call to it
fails at node2's endpoint (`connection refused`), long before node2 returns.
A call node2 routes after its return but before it holds the late app's hosted
identity contract fails with `route_not_found`: the pull of a missing contract
was deleted, and that window is accepted. The oracle waits until node2 names
node1 as the late app's host, which is the evidence that node2 received the
contract through its swarm state follow, and judges node2's app's first call
after that. It no longer judges node2's app's very first call to the late app.

Spec: `.ai/system/topics/app-routing.md` (Reach). Bound: D11, 60 s per churn
step. Ticket: https://wiki.satforge.dev/doc/qArE8Rfm7T
