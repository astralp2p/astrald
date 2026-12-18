# expel-cross-traffic

After the User bans node3, no swarm discovery and no relayed query crosses the
ban, in either direction, while apps and swarm follows that used those paths
stay live through it.

- **after** `swarm-roster-sync` (node1, node2, node3 in the User's swarm) ·
  **destroys** `true` — a ban cannot be lifted · **host_listener** — the apps
  serve handlers on the test host.
- **driver** `script.py` with the Go program `driver/` — the Go program serves
  a pinger app on node1 and one on node3, a provider of the service
  `expel-cross-traffic` on node3 with an open binding, and swarm follows of
  that service on node1, node2 and node3, each an app registered on its own
  node that asks for no discovery clause. node1's follow opens once node2 and
  node3 hold its app's hosted identity contract (`tests/e2e/internal/swarm`
  `AwaitHost`, within 30 s each). Once node1's follow holds the provider's
  offering and node2 names node3 as the host of node3's app, the User expels
  node3 on node1. Once node2 holds the ban, the
  Go program asks node2's `apphost.hosts` for both apps and pings both from
  node2; node2's links to node3 are listed before and after. The flow holds
  30 s after the expel, and node1's and node2's links to node3 are listed at
  its end. Every node's log is tapped across the flow (`lib/nodelog.py`).
- **oracle** `verify.py` —
  - setup was live: node1's follow held node3's offering, and node3's carry
    ran `services.discover` on node1 and node2's carry ran it on node3, before
    the ban;
  - every node logged the ban; from 1 s after it on each node, node1 and node2
    log no `services.discover` with node3, and node3 logs no
    `services.discover` with node1 or node2;
  - node2's `apphost.hosts` names node1 for node1's app and no host for node3's
    app; node1's app answers node2 within 5 s; the query to node3's app fails,
    node3's app serves nothing, and node2 opens no new link to node3 while it
    routes;
  - node1 logged node3's answer to its ban (`<id3> answered its ban, refusing
    its links`) within the window: the expelling node pushes the ban to node3
    until node3 answers (`mod/user/src/expel.go` `Expel`);
  - on node1, and on node2 when it logged the answer, from 1 s after the
    answer the node logs no `added …-link with <id3>`, and at the end of the
    30 s window it lists no link to node3. node2 pushes the ban to node3 only
    when the ban enters its SwarmState while it is linked with node3, or at
    node3's next link with it, so a node2 that logged no answer is
    judged on discovery alone: a node admits an expelled node's
    links until that node answers a push of its own ban from it
    (`.ai/system/protocols/user/README.md`, link admission). A link node2
    holds to node3 in the milliseconds before the answer is therefore not a
    failure.

Spec: `.ai/system/topics/app-routing.md` (Resolving the host, Authorizing the
relay), `.ai/system/protocols/user/README.md` (link admission). Decision: A2G8
option b. Tickets: https://wiki.satforge.dev/doc/qHhjbojGwM,
https://wiki.satforge.dev/doc/LIPwsObl5m

## Which discoveries cross before the ban

No contract grants an app `DiscoverServiceAction` any more: only the User and a
swarm manager hold it (`mod/user/src/authorizers.go`,
`mod/services/src/authorizers.go`), so no app asks for a discovery clause. A
member answers a discovery carried to it only for a carrier that may discover
the service there (`mod/services/src/op_discover.go` `admitCarry`,
`authorizeDiscovery`):

- node1 holds the manager role, and an app it hosts sees open offerings as a
  swarm caller, so node1's follow holds node3's provider: the discovery from
  the swarm to node3 is answered until the ban. node3 answers it only once it
  holds the follow app's hosted identity contract, so the driver waits for it.
- node2 and node3 are Members, so every member refuses their carries. Each
  carry is a `services.discover` with the member all the same, and a refused
  carry retries on the follow's backoff (`mod/services/src/swarm.go` `carry`),
  so node2's carry to node3 and node3's carries to node1 and node2 are still
  the paths the ban must stop.

The provider moved from node1 to node3, so that the answered follow, which can
only be node1's, has an offering across the ban to hold. Not judged any more:
that a Member's follow holds an offering of another member before the ban.

## What it does not judge

- The inbound relay check (`mod/nodes` `admitsRelayer`). A relayed query from
  node3 reaches a member's check and is refused there; the oracle reads no log
  of that refusal, and the unit tests in `mod/nodes/src` hold the check.
- One app identity hosted on two nodes. `apphost.register` mints an identity
  per node (`topics/app-routing.md`, The contract an app signs), so the probe
  uses one app on node1 and one on node3.

## Observed

A member's follow may retry its carry to node3 once in the first tens of
milliseconds after the ban, when node2 re-links to node3 before its member
set refreshes: a run logged one `services.discover` on node3 26 ms after node2
removed node3. The 1 s grace leaves that in-flight retry out; a carry that
keeps retrying shows within it.
