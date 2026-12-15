# link-dead-peer-keepalive

A link whose peer stops responding closes within the transport's idle
interval N plus its ping timeout T, and a stream over it ends with it.

- **after** `link-idle-keepalive` (node1 and node2 linked siblings; tcp and
  kcp `link_idle_ping` and `link_ping_timeout` 2 s on both) · **destroys**
  `true` · **local_only** — it signals node2's astrald by its pid
  (`lib/nodeproc.py`).
- **driver** `script.py` — taps node1's log, waits until node1's links to
  node2 hold still, and opens `user.follow_swarm_state?follow=true` on node2
  with node1's own token. It freezes
  node2 with SIGSTOP and at once queries `node2:user.info`; it polls node1's
  links every 0.2 s until none leads to node2, then resumes node2 with
  SIGCONT and polls both ends until they are linked again. It records the
  `dead_peer_keepalive` fact.
- **oracle** `verify.py` — node1 lists no link to node2 within N + T + 2 s
  of the freeze; node1 logged each closed for `ping timeout`; the stream
  ended within N + T + 2 s; the query ended as unavailable (rejected 7)
  within N + T + 2 s; the pair relinked within 60 s of the resume.

Changed stream: the stream used to be `log.listen` on node2, opened as the
User through node1, and node2 admitted node1 relaying for the User. Relaying
as the User ends for every member, so node1 asks as itself. node2 serves
`user.follow_swarm_state` to a sibling under SeeSwarm, and with `follow` the
stream stays open until a side closes it, as `log.listen` did.

SIGSTOP keeps node2's sockets open, and its kernel still acknowledges what
node1 sends, so TCP never fails on its own: only the keepalive probe finds
the link dead.

A query still waiting for its response when the link closes ends as
unavailable at once, so the keepalive bounds it too.

Spec: astral-docs `topics/link-mux.md`, Keepalive and Sessions;
`core-definitions/query.md`, Routing outcomes.
