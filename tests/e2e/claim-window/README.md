# claim-window — an unclaimed node signs the claim contract and nothing near it

Node setup asks `auth.sign_contract` for the user→node contract as node1, a
caller the signer rule refuses on both parties. While node1 is unclaimed the
guard admits that one contract: issued to node1 by an identity other than
node1, carrying exactly the one permit of the Privileged tier that
`user.NewMembership` writes, expiring no later than the default validity of a
membership allows, asked by node1's own session. An identity node1 minted is
admitted as issuer. The driver builds the contract itself (`lib/claim.py`), as
a remote peer does.

- **env** node · **start** `null` · **saves** —
- **driver** `script.py` — confirm node1 is unclaimed, register an app, then
  ask as node1's token for the claim contract of a stranger's key, the
  claim issued by node1, the claim issued by the app, the claim with an extra
  sudo permit, and the claim valid for a century. As the app, ask for the
  stranger's claim. Record what came back and whether node1 is still unclaimed.
- **oracle** `verify.py` — the stranger's claim passed the guard and failed at
  signing, the app's claim was signed, the four near misses were refused by the
  guard, and node1 is unclaimed.

## What this proves that the unit tests do not

The unit tests hold the exception with a stand-in claim state and a stand-in
signer rule. This drives the real user module's claim state before any
contract exists, an app identity `apphost.register` minted as issuer, and an
apphost session authenticated with node1's token, which apphost routes as
node1's identity.

## Why node1's token and not an anonymous session

The step-by-step setup ops, `auth.sign_contract` among them, run with the
node's token (`.ai/system/topics/node-setup.md`). A session without a token
reaches only the ops of the gate's `tokenless` list.

## Why the issuer is a stranger

The guard and the signing are separate steps. The stranger's key is the
secp256k1 generator point, whose private key node1 does not hold, so the claim
contract fails at signing (`sign as issuer: no signing scheme available for
key …`) once the guard admits it, which tells a guard refusal from a signing
failure.

## Why the driver checks the claim state first

The window exists only on an unclaimed node, and the runner's states name no
such state. A selection that pulls in a two-node prereq runs this test after
`bootstrap-user-software-key`, where every probe reads as a broken guard. The
driver fails there as a driver error, so the report names the order and not
astrald. Run it alone or in `main.suite` order.
