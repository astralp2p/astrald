# signer-app

An app holds a key the node does not, claims it on a `crypto.register_signer`
binding, and signs for it. This is the path a hardware signer takes.

- **env** node · **start** `null` · **saves** — · **nodes** `signer1`, and
  `signer-key`, which makes the User
- **driver** `script.py` — `signer-key` makes the User with `user.bootstrap`, so
  the key is its own, and `signer1` joins its swarm (`lib/swarm.py`, `admit`):
  `signer1` holds a membership of the User and no key of it. The script then
  runs `driver/` (Go, this repository's astral-go) in `drive` mode with the
  User's key, because the flow needs local signing and astral-py has no curve
  math without `coincurve`. An app binds the User's key on `signer1`. The User
  then signs a text through the app, and a hash through a second binding of the
  same key for `asn1`; the node verifies each signature. It then probes the
  rules of a binding.
- **oracle** `verify.py` — every step held, and `signer1` still answers as the
  User's node after the app is gone, while nothing signs under the User's key.

why the join: the claim this test made, a User key only the app holds, signed
the contract of `signer1` through the app, with mixed schemes (`bip137` from the
app, `asn1` from the node), and the ops that claim went through are gone.
`user.bootstrap(key=...)` now claims a node with a key only an app holds, but
the app binds the key before the claim, and nothing grants
`mod.auth.register_signer_action` on an unclaimed node since `apphost.register`
lost its node-local grant. The membership of a joining node is signed on the
node that holds the key; here that is `signer-key`, and `signer1` holds none, so
the binding rules below read as before.

The `asn1` binding opens after the text is signed and closes after the hash:
while an `asn1` pair for the User's key is live, the node signs an object as the
User under `asn1` rather than `bip137` (`Sign` in `mod/crypto/src/module.go`).

A key the node holds never reaches an app, so the driver also claims an app's own
key, which the node holds, and confirms the app sees no request for it.

`signer1` and `signer-key` are this test's own nodes. The test leaves `signer1` a
member of a User whose key only `signer-key` holds.
