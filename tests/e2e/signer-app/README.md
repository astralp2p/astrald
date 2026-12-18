# signer-app

An app holds a key the node does not, claims it on a `crypto.register_signer`
binding, and signs for it. This is the path a hardware signer takes.

- **env** node · **start** `null` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go) in
  `drive` mode, because the flow needs local signing and astral-py has no curve
  math without `coincurve`. The driver appoints the manager of `signer1` with
  `sys.register_manager`, binds a User key that only the driver holds as the
  manager, and claims `signer1` for that User with `user.bootstrap` in key
  mode. The binding signs the claim, so the contract carries mixed schemes:
  `bip137` from the app and `asn1` from the node. The User then signs a text
  through the app, and a hash through a second binding of the same key for
  `asn1`; the node verifies each signature. It then probes the rules of a
  binding.
- **oracle** `verify.py` — every step held, and `signer1` still answers as the
  User's node after the app is gone, while nothing signs under the User's key.

why the manager: an unclaimed node grants `mod.crypto.register_signer_action` to
its manager alone (`mod/sys` authorizers), and only until the claim. The
bindings after the claim, the `asn1` one and the rebinding after the forgery,
ask the User for the action with `apphost.request_contract`
(`tests/e2e/internal/provider`, `RequestClauses`): it is a grantable action, so
an app that holds a hardware key gets it from the User by contract.

The `asn1` binding opens after the claim and closes after the hash: while an
`asn1` pair for the User's key is live, the node signs an object as the User
under `asn1` rather than `bip137` (`Sign` in `mod/crypto/src/module.go`).

A key the node holds never reaches an app, so the driver also claims an app's own
key, which the node holds, and confirms the app sees no request for it.

`signer1` is this test's own node. The test leaves it claimed by a User whose key
no longer exists anywhere.
