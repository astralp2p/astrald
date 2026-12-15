# app-request-approval — an app raises requests and hears their outcomes

An app asks its host for a yes or no with `apphost.request_approval`, which
files an app request in SwarmState at the level the app names: `user` or
`manage_swarm`. The host closes the request with its result once an answer
it may act on arrives, and tells the app the outcome, `approved`, `declined`
or `expired`, on the app's stream or, when the stream is gone, by calling the
app's `apphost.request_answered` until the app acks. Each outcome reaches the
app once it acks, across a restart of the host.

- **env** node · **start** `null` · **saves** — · **destroys** `true` — the
  driver claims ar1 from new words and ar2 joins it, and their sets keep the
  app's requests.
- **roster** ar1 and ar2, fresh. **restart** ar2.
- **driver** `script.py` — appoint a manager on ar1 with
  `sys.register_manager` and claim ar1 from new words with `user.bootstrap`,
  so ar1 holds the User's key and ManageSwarmAction; ar2 joins through ar1.
  It starts the app (`driver/`, Go, this repository's astral-go) as a
  long-lived process (`lib/apps.py`): the app registers on ar2, which ar1
  approves on its own, serves `apphost.request_answered`, and files four
  requests. The driver answers them: (1) level `user`, the app waits on its
  stream, the manager approves `as=user`; (2) level `manage_swarm`, the app
  left the stream, ar1's node token approves `as=node`; (3) level
  `manage_swarm`, open for 30 s, the app left, ar2's node token approves
  `as=node` and is refused; (4) level `user`, the app left, the manager
  declines `as=user`, and the app's handler acks no delivery of it before
  ar2 registers the handler again. The driver waits until 1 ended on the
  stream, 2 and 3 were delivered by callback and 4 had a refused delivery,
  and records each answer, the requests and the app (`app_request_approval`).
- **oracle** `verify.py` — ar2 restarted once and the app is the same
  process. ar2's node approval of 3 answered `no power`. Request 1 ended
  `approved` on the stream and no callback delivered it; 2 reached the app
  once, `approved`, and 3 once, `expired`, by callback; 4 was refused before
  the restart and acked once after it, `declined`. Every callback came from
  ar2, with ar2's result and the answer it names (none for `expired`), and
  none followed an ack in the next 30 s. ar1 and ar2 hold the same results:
  approved for 1 and 2, declined for 4, none for 3.

why Go: astral-py has no client for the app request ops and no codec for
their entries. why `host_listener`: ar2 dials the app's handler on the test
host, and the app outlives the restart of ar2, as in
`app-node-restart-reconnect`.
