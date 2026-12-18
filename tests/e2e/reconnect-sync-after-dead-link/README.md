# reconnect-sync-after-dead-link

A new link to a sibling makes a node ping its older links to that sibling
once; a dead older link closes within its ping timeout, and the SwarmState
follow that link carried reopens over the new link.

- **after** `adopt-node` (node1 and node2 linked siblings) · **destroys**
  `true` — node1 and node2 end with a link through a relay that drops every
  byte closed, and node1 holds an app no other test expects.
- **config** node1's and node2's tcp and kcp `link_idle_ping` 600 s and
  `link_ping_timeout` 3 s.
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go):
  - a TCP relay on the test host at node2's `host_ip` forwards to node1's
    `lan_endpoint`; node2 links to node1 through it (`nodes.new_link` with
    the relay's endpoint), and node1 closes every other link to node2
    (`nodes.close_link`), until both nodes hold the relayed link alone;
  - once the relay has forwarded no byte for 1 s (at most 30 s, else the
    driver fails), it starts dropping every byte in both directions and keeps
    both connections open, so each node holds a link that takes bytes and never
    answers;
  - an app registers on node1; its hosted identity contract goes into the dead
    link, and 17 s later `apphost.hosts` on node2 does not name node1 for the
    app;
  - node2 links to node1 at node1's `lan_endpoint`. The driver records how long
    node1 keeps the relayed link in `nodes.links` after that, and how long
    until `apphost.hosts` on node2 names node1 for the app.
  `script.py` records node1's log (`log.listen`) while `driver/` runs: the
  close of a link to node2 on its ping timeout.
- **oracle** `verify.py` — every step held, node1 dropped the relayed link
  within 10 s of the new link (the 3 s ping timeout plus slack), node1 logged
  that close, `apphost.hosts` on node2 still names node1 for the app, and
  node2's SwarmState, read with `user.follow_swarm_state`
  (`lib/joinreq.py`), holds the app's hosted identity contract for node1.

The 600 s idle interval keeps the keepalive from closing the dead link on its
own (tcp: 15 s + 10 s by default); otherwise the keepalive, not the probe a
new link starts, would close it.

Without the probe nothing pinged the relayed link on the new link, which
stayed pooled for the whole idle interval, and the follow of node1 that node2
holds stayed on it: node1's new entries travel the stream into the dead link.
The probe is `LinkPool.probeOlderLinks` (astrald `mod/nodes/src/link_pool.go`);
the follow reopens through `swarmChanged` (`mod/user/src/swarm_sync.go`),
which every `LinkCreatedEvent` reports.

The report the new link raises folds into a rerun behind the follow on the
dead link, and the rerun reopens the follow over the new link once the probe
closes the dead one. The app on node2 therefore proves the probe and the
reopened follow together; the log check proves the close came from the ping
timeout.

A query that times out with no response over a link also wakes that link's
ping (`onSilentTimeout`, `mod/nodes/src/mux.go`). A black hole that starts
while the exchanges of the relayed link are in flight lets a query time out,
and the 3 s ping timeout then closes the link before node2 relinks, so node2
would learn the app without the probe. The driver therefore waits until the relay has
been quiet for 1 s before it black-holes.

The relay stands in for a path that vanished without a reset, as a phone's old
Wi-Fi link does after the phone moves to mobile data. netsim `leave-lan`
(`tor.suite`) covers the same path over a real address change.
