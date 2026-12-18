# claim-window — an unclaimed node's own session is refused the claim contract

Node setup used to ask `auth.sign_contract` for the user→node contract as
node1, a caller the signer rule refuses on both parties, and the guard admitted
that one contract while node1 was unclaimed. The exception is gone: a node is
claimed by `user.bootstrap` or `user.join`, and neither asks this op. node1's
own session, on an unclaimed node, is held to the signer rule like every other
caller. The driver builds the claim contract itself (`lib/claim.py`), as a
remote peer does.

- **env** node · **start** `null` · **saves** —
- **driver** `script.py` — confirm node1 is unclaimed, register an app, then ask
  as node1's token for the claim contract of a stranger's key, the claim issued
  by node1, the claim issued by the app, the claim with an extra
  `mod.objects.read_object_action` clause, and the claim valid for a century. As
  the app, ask for the stranger's claim. Record what came back and whether node1
  is still unclaimed.
- **oracle** `verify.py` — every probe was refused by the guard naming the
  issuer, none read as a missing key, and node1 is unclaimed.

## What this proves that the unit tests do not

The unit tests hold the guard with a stand-in signer rule
(`TestSignContractRefusesNodeClaimContract`). This drives the real user
module's unclaimed state before any contract exists, an app identity
`apphost.register` minted as issuer, and an apphost session authenticated with
node1's token, which apphost routes as node1's identity.

## Why node1's token and not an anonymous session

The step-by-step setup ops, `auth.sign_contract` among them, run with the
node's token (`.ai/system/topics/node-setup.md`). A session without a token
reaches only the ops of the gate's `tokenless` list.

## Why the issuer is a stranger

A refusal by the guard and a failure at signing are separate steps. The
stranger's key is the secp256k1 generator point, whose private key node1 does
not hold, so a claim contract the guard admitted would fail at signing (`sign
as issuer: no signing scheme available for key …`). The oracle requires the
guard's `authorize issuer:` and rejects `sign as`, which tells a refusal from
an admission that failed later.

## Why the driver checks the claim state first

The scenario judges an unclaimed node, and the runner's states name no such
state. A selection that pulls in a two-node prereq runs this test after
`bootstrap-user-software-key`, where node1 reads as claimed and the probes
prove nothing about an unclaimed one. The driver fails there as a driver error,
so the report names the order and not astrald. Run it alone or in `main.suite`
order.
