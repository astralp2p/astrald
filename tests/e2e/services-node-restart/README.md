# services-node-restart

A provider app's node restarts, and a follow of its service on another node
removes the offering and then shows it again: the provider app re-registers
with the token it holds and advertises again, and the follow, which never
ended, receives the same provider's offering available once more.

- **after** `adopt-node` (node1 and node2 in one swarm) · **restart** `node2` ·
  **restart_kill** (node2 is killed, not stopped) · **destroys** (every restarting test does) · **host_listener** — both apps
  are processes on the test host; the provider binds at node2's `host_ip`.
- **driver** `script.py` — builds `driver/` (Go, this repository's astral-go)
  and starts two long-lived apps with `lib/apps.py`:
  - `driver provide` on node2: registers a provider app node2 hosts and
    serves the op `services_node_restart_echo` through the SDK's
    `AppRegistrar`, which keeps the bind session and re-attaches the handler
    whenever the session ends. A registration hook advertises the service
    `services-node-restart-echo` (open) on every attach, and the app's state
    file records the attach count, the advertise count and every ask the node
    sent it to evaluate the offering.
  - `driver follow` on node1: follows the service with `reach=swarm` as a
    consumer app the driver registered on node1, once `apphost.hosts` on node2
    names node1 for it, within 30 s (`APP_TOKEN`): node2 answers the follow
    node1 carries in the consumer's name only once it holds the consumer's
    hosted identity contract, which sync alone delivers. Every event of the
    stream (an update, a Removed, the initial outcome, an error) goes into the
    app's state file, in order, with the offerings it holds.
  The driver waits until the follow holds the provider, calls the provider once
  from a fresh app on node1 (`driver call`), and records the apps' identities
  and pids, node2's restart count and endpoint, the provider's attach and
  advertise counts and how many events the follow had. It then exits; both
  apps keep running.
- **runner** — kills node2 (SIGKILL) and starts it again between driver and
  oracle. node1 is not
  restarted, so the follow's stream on node1 is one stream across the whole
  story. node2 comes back on its leased endpoint with its token table and
  grants read from the database.
- **oracle** `verify.py` — node2 restarted once, node1 not, and node2 kept its
  endpoint; the provider and consumer processes are the same pids and alive.
  Within 90 s the follow's events after the driver's count hold a Removed
  naming the provider's offering, with cause `member_lost` (below), and,
  after it, an update making the same
  provider's offering available again; the follow did not end and holds the
  offering. The provider's own record shows another registration, another run
  of the advertise hook with a binding open, and an ask to evaluate the
  offering for the consumer stamped after the Removed and no later than the
  return. Then, apart from the follow, a fresh app on
  node1 runs a one-shot swarm discovery (`driver discover`) that finds the
  same provider alone with a complete outcome, and a fresh caller on node1
  calls the provider by its identity, retrying for 90 s, and is answered
  `echo, <that caller>`.
- **recorded, not judged** — how long the provider is gone (the gap between
  the Removed and the second update), the registrar's error at the disconnect
  and the first call error are printed in the oracle's log: the gap depends on
  node2's boot, the registrar's backoff and node1's retry of the lost member.

The follow is a long-lived app because a driver's own processes end with it,
and the restart comes after the driver: a follow opened in the driver could
not be read by the oracle. node1 is not restarted, so its follow is the one
stream that sees the whole story.

The runner kills node2 rather than stopping it (`restart_kill`). A gracefully
stopping node2 retracts the provider's binding and may send its own Removed over
the open link before the link ends, which node1 forwards with cause
`member_removed`; that race made the cause vary between runs. A killed node2
sends nothing, so the removal reaches the follow by one path: node1's `carry`
(`mod/services/src/swarm.go`) calls `Lost` on the member when the stream to
node2 ends, with cause `member_lost`, which the oracle requires. The return is
node1's `carry`
asking node2 again on its next link or after a backoff, and node2's
`Register` re-evaluating the new binding for the follows it already holds.

The new binding may open before the handler's new registration. The SDK's
`Provider` keeper re-advertises as soon as the node ends a binding
([services.advertise.md, Liveness](../../../.ai/system/protocols/services/ops/services.advertise.md#liveness)),
and the registrar attaches the handler on its own backoff; the hook's `Serve`
then finds the binding open and opens none. The oracle therefore places the
ask after the Removed, not after the new attach: node2 was dead before node1
sent the Removed, so a later ask comes from a binding on the restarted node2.

The oracle runs callers as programs (`driver call`, `driver discover`):
astral-py speaks the pre-v1 Services wire.

Distinct from `services-provider-gone`, which ends the provider's binding on a
running node, and from `app-node-restart-reconnect`, which proves a caller
reaches the reconnected provider but never discovers it.

The service is advertised open, and the consumer holds no discovery
permission: a contract no longer grants an app `DiscoverServiceAction` (only the
User and a swarm manager hold it, `mod/user/src/authorizers.go`,
`mod/services/src/authorizers.go`), so it asks for no clause. It is hosted on
node1, so it is a swarm caller and sees the open offering
(`isSwarmCaller`, `mod/services/src/visibility.go`); the follow's
`services.not_granted` names the service, which the oracle accepts and nothing
else. The test no longer follows under a clause granted to the app. A caller
without the permission sees nothing of a private offering; this test does not
assert that (`app-discover-local` and `services-swarm` do).
