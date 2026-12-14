# app-register-reattach

A token-less `apphost.register` with a nonce re-attaches to the request it
filed and receives a token of the same app. A call with another nonce, or with
none, files a request of its own and never receives that app's token (held
decision S8).

- **env** node · **start** `bootstrap-user-software-key`'s world · **saves** —
- **driver** `script.py` — with no token, registers on node1 under one name
  through `lib/registration.py`, which passes the `nonce` argument the pinned
  astral-py client does not send: with nonce A, with nonce A again, with nonce
  B, and twice with no nonce. node1 is the User's node, a ManageSwarm member,
  so it approves each request it files. The driver records each call's nonce
  and the token it was answered.
- **oracle** `verify.py` — the two calls with nonce A were answered two
  different tokens of one app; every other call was answered an app of its
  own; each token authenticates as its app (`apphost.whoami`); node1 lists two
  tokens of nonce A's app and one of each other app; `user.swarm_requests`
  on node1 lists four requests node1 filed under the name, each `fulfilled`,
  with the SHA-256 of nonce A, of nonce B, and none twice.

## Why the requests are counted

A second call with nonce A that filed a request of its own would still be
answered a token, of a new app, and a call without a nonce that re-attached
would be answered an app it does not own. The tokens show the second; only the
requests node1 filed show the first: four, not five.

## Why the hash is read

The request holds the SHA-256 of the nonce, never the nonce: every member
reads the request, and whoever knows the nonce takes the app's token. The
oracle computes each hash and finds it in the request filed for it.
