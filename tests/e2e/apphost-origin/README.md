# apphost-origin — a swarm sibling cannot mint a token on its peer

The User reaches `apphost.create_token` and `apphost.list_tokens` on node1. A
swarm sibling asking as itself does not.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — ask node1 for a token and for its token list through
  node2's own token. Record what came back, and what the same two ops do for the
  User locally on node1 in the same run.
- **oracle** `verify.py` — the control calls answered, both probes were refused,
  each refusal reads `origin not allowed: network`, and node1 holds no token for
  the identity the probe named.

## What this proves that the unit tests do not

The token ops answer to
`mod.auth.admin_manage_apps_action`, and the User identity holds it. That check
does not keep the ops off the network by itself: the origin refusal does. A
sibling reads `origin not allowed: network`, not the authorization check's
`not permitted`.

The unit tests hold each half: that an op refuses a query stamped with network
origin, and that the authority is asked for a local one. Neither runs the path
between them — a real link, `mod/nodes` stamping the origin, and `core.Router`
carrying it to the op. This drives that path.

## Why the control calls matter

A refusal and a broken op leave the caller holding the same nothing. The driver
records `apphost.create_token` and `apphost.list_tokens` answering the User on
node1, in this same run and on the same node, and the oracle checks those first.
Without them the test would stay green against a node whose apphost was down.

The oracle also requires each failure to *read* as a refusal. A timeout, a lost
route or an unreachable node would otherwise keep this green with the guard
gone.

## Why the sibling asks with its own token

Changed assertion: the sibling used to mint a User token on node2 and send the
two ops to node1 as the User, which node1 admitted as a swarm node relaying for
the User. Relaying as the User ends for every member, and once it has ended node1
rejects such a query before any guard runs. node2 asks as itself, with its own
token, which behaves the same before and after. The assertion that remains is
the guard's refusal text, which the oracle reads. The guard is no longer the one
thing standing between a sibling and a minted token, because node2 as itself
holds no User authority on node1 either; the unit tests of each op hold that
part.

## Why the oracle lists node1's tokens itself

The driver reports whether it was refused; whether anything was nevertheless
minted is a separate claim, and one the driver is the wrong party to make. The
oracle asks node1 directly for the tokens it holds for the probed identity. A
refusal that still left a token behind would otherwise read as a pass.
