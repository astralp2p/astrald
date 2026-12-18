# swarm-apps-talk

Four apps started together on four siblings find each other through a
`reach=swarm` follow, and each first call to each reported provider answers,
over tcp and again over kcp alone. This is F1 of the E2E tests exhibit, the
flow of the report "first connection to a new provider fails with
`route_not_found`" (taD5d1d8Zn; zuIhqtHhEG, DFOeFfSVqd), as far as the call is
made once the consumer's node holds the provider's contract; see "What changed
with the auth roles". `relay-contract-race`
(M1) makes the same calls once each consumer's node holds the provider's
contract and, over kcp, `swarm-apps-matrix-kcp` (M14).

- **after** `swarm-four-siblings` (four siblings, every pair linked) ·
  **destroys** `true` — the kcp phase turns tcp dial and listen off on every
  node through the tree.
- **host_listener**: each mesh app binds its handler on the test host at its
  node's `host_ip`.
- **driver** `script.py`, two phases:
  - `tcp`: the driver registers four fresh apps and waits, within 30 s,
    until every node holds each remote app's hosted identity contract; a mesh
    app (`tests/e2e/internal/meshapp`, `lib/meshapps.py`) then starts on each
    node in one pass as the registered app, service `f1-tcp`, `period=0`. Each
    app advertises, follows the service with `reach=swarm` as the User on node1,
    and calls each provider the follow reports once, as itself. The driver
    waits at most 60 s until every app finished a first call to each of the
    three remote providers, keeps the states and call logs, and stops the
    apps;
  - `kcp`: the driver registers four fresh apps and waits for the same
    contracts while the links are still tcp, then `lib/kcponly.py` turns tcp
    dial and listen off on every node, gives each node the others' kcp rows,
    closes every non-kcp link and links each pair over kcp; then the four apps
    start as the registered apps, with fresh identities and fresh contracts;
  - it records `swarm_apps_talk`: `{tcp, kcp_join, kcp}`, each phase
    `{starts, complete, states, calls, links_start, links_end,
    tcp_settings}`.
- **oracle** `verify.py`, per phase:
  - the four apps started within 2 s of each other;
  - 12 of 12 ordered pairs: the provider was reported and the first call
    answered `ok`;
  - each first call ended at most 10 s after the report;
  - each consumer called each provider once, and each provider served each
    remote consumer exactly once;
  - phase `kcp`: the join settled, every link at the phase's start and end is
    kcp, and tcp dial and listen read false on every node.

A call routes through the hosted identity contract the consumer's node holds,
which its SwarmState follow of the host delivers (astral-docs
`topics/app-routing.md`, Resolving the host; Reach). The 10 s bound is the
umbrella's discovery-to-first-query bound. A mesh app records a call `ok` only
when the reply is `hello, <the calling app>`.

## What changed with the auth roles

A contract no longer grants an app `DiscoverServiceAction`: only the User and a
swarm manager hold it (`mod/user/src/authorizers.go`,
`mod/services/src/authorizers.go`), so the apps no longer ask their host for a
discovery clause, and the follow is the User's, on node1, which sees every
node's providers. The calls stay the apps'. The clause request used to hold each
app back until node1 had approved it, which let the swarm state sync deliver
every hosted identity contract before the first call; without it a run that
registered the apps as the phase started read 9 of 12 first calls `ok` over
tcp, the three that failed being `route_not_found` to node3's app, because
discovery shows a provider before the consumer's node holds the provider's
hosted identity contract. The driver now waits for the contracts before it
starts the apps in both phases, so the scenario no longer judges that race: the
first call to a provider the consumer's node holds no contract for is not
tested here, and `relay-contract-race` makes the same calls with the contract
held.
