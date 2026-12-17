# app-query

An app served on node1 answers a query node2 issues, and the object it stores
as a side effect is on node1 afterwards.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — the User registers an app on node1; once
  `apphost.hosts` on node2 names node1 for it, the app serves a handler through
  `Client.serve` on its own token, bound at node1's `host_ip`; node2 queries
  the app's identity; the service closes.
- **oracle** `verify.py` — the answer is the id the payload hashes to, and
  node1's `local` repo holds exactly those bytes.

An app extends the node that hosts it: it registers a handler through
`apphost.bind` and `apphost.register_handler`, and astrald routes queries to
it. That is the platform's core promise and it had no coverage — every existing
test drives ops the node itself implements, so a regression in app routing was
invisible to the whole tree while `main.suite` stayed green.

## The identity the handler answers for

`apphost.register_handler` takes no identity: astrald registers the handler
under the query's caller (`mod/apphost/src/op_register_handler.go`), and it
refuses the node identity. So the app serves over its own token, and node2
targets the app's identity.

node2 routes to the app through the hosting contract node1 signed at
registration (`mod/apphost/src/query_preprocessor.go`). That contract reaches
node2 by the swarm state sync alone, so a query sent before it arrives fails
with `route_not_found`. The driver waits, within 30 s, until `apphost.hosts` on
node2 names node1 for the app (`lib/swarm.py` `await_host`), and then calls
once.

The handler stores through node1's own token: an app holds no StoreObjects.

`user_token` authenticates on node1 alone. node2 asks as itself, which is the
caller this test wants anyway: a swarm member reaching an app on a peer.

## One answer, two independent claims

The app answers the ObjectID of what it was sent and stores those bytes as it
goes, so a single round trip carries two things the oracle can check without
asking the app anything:

- the id is a content hash the oracle recomputes from the payload itself;
- the bytes are in node1's repository, or they are not.

Either alone is weak. The answer could come from an app that hashed and stored
nothing; the object could have been put there by anything. Together they say a
query reached the app, the app wrote what it was sent, and the answer came
back.

The service is closed before the driver exits, so the app is gone by the time
the oracle runs. The oracle judges what was left behind, never a live process
it could interrogate.

## Traps

`serve()` returns only once the first registration cycle has completed, so
there is no registration race to sleep through. A wait added to compensate for
a race the SDK already closes would make this test green for the wrong reason.
The op is mounted just after, and a query arriving in that window would be
skipped rather than queued — harmless here, since the sibling connects
afterwards.

The query carries an explicit 15 s deadline. A broken route does not answer, it
hangs, and the client's default is 60 s; the verdict is the same either way and
this one arrives four times sooner.

The payload carries no spaces or colons. The wire form is `op?param=value`, and
a value that needs escaping is a second thing to get wrong in a test that is
not about query-string encoding.
