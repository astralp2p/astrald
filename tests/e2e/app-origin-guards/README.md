# app-origin-guards — a swarm sibling cannot register, host or discover on its peer

The User reaches `apphost.register`, `apphost.register_handler` and
`services.discover reach=swarm` on node1. A swarm sibling asking as itself
does not.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — send node1 the three ops through node2's own token
  (`target=node1`, no `for=` on the discovery). Record what came back, and what
  the same three ops do for the User locally on node1 in the same run, and how
  many tokens node1 holds before and after.
- **oracle** `verify.py` — the control calls answered, each probe was refused
  and reads as its guard's refusal, and node1 holds the same tokens it held
  before the probes.

## What this proves that the unit tests do not

`apphost.register` and `apphost.register_handler` answer a query off a link
with `origin not allowed: network`; `services.discover` answers
`reach=swarm` off a link with an error that says an app asks only its own
node. A sibling reads the guard's refusal, not the authorization check's
`not permitted`.

The unit tests hold each half: an op refuses a query stamped with network
origin. Neither runs the path between them — a real link, a real relay,
`mod/nodes` stamping the origin, and `core.Router` carrying it to the op. This
drives that path.

## Scope

`apphost-origin` already covers `apphost.create_token` and `apphost.list_tokens`,
and `services-advertise-identity` covers `services.advertise` over a link. This
test covers the three ops neither reaches.

`services.discover` refuses differently from the two apphost ops, and the
oracle expects each op's own text. The discovery refusal is an `error_message`
reading `reach=swarm is accepted only from a local app`; only its head is
matched. A discovery relayed over a link without `reach=swarm` is not refused:
the node answers from its own providers.

Since provider visibility (#414), a discovery caller without a permit is no
longer refused; it sees nothing. The control discovery therefore names a
service nobody advertises and asks only that the node run it to its end.

## Why the control calls matter

A refusal and a broken op leave the caller holding the same nothing. The driver
records each op answering the User on node1, in this same run and on the same
node, and the oracle checks those first. Without them the test would stay green
against a node whose apphost or services module was down.

The oracle also requires each failure to *read* as that op's refusal. A
timeout, a lost route or an unreachable node would otherwise keep this green
with the guards gone.

## Why the sibling asks with its own token

Changed assertion: the sibling used to mint a User token on node2 and send the
three ops to node1 as the User, which node1 admitted as a swarm node relaying
for the User. Relaying as the User ends for every tier, and once it has ended
node1 rejects such a query before any guard runs. node2 asks as itself, with its
own token, which behaves the same before and after. The assertion that remains
is the guard's refusal text, which the oracle reads: the origin guard answers
`origin not allowed: network` and the discovery guard answers `reach=swarm is
accepted only`. The guard is no longer the one thing standing between a sibling
and the op, because node2 as itself holds no User authority on node1 either; the
unit tests of each op hold that part.

## Why the oracle lists node1's tokens itself

Whether `apphost.register` was refused and whether an identity was nevertheless
provisioned are two claims, and the driver is the wrong party for the second.
Provisioning always creates an access token, so the oracle lists node1's tokens
and requires the count the driver took before the probes, and the control's
identity among them.

## Limits

No op lists a node's registered handlers, so a handler registered by a missing
guard is seen only as the op answering. The control's handler is removed by
closing its `apphost.bind` session; it points at a dead endpoint and is never
called.
