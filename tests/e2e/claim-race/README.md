# claim-race — of many claims at one instant, exactly one wins

A node is claimed once. The user module's `claim()` checks for an active
contract and sets one under `mod.mu`, so the check and the set are one
transition (`mod/user/src/contracts.go`). Without the lock or the check, two
claims that arrive together both pass, the second contract replaces the first,
and the node answers two Users that each believe they own it. This test fires
twelve distinct Users' claims at one fresh node at once, on four nodes, and
holds each node to one owner.

- **env** node · **start** `null` · **saves** — · **destroys** its world: it
  claims every node of its roster
- **roster** `race1` … `race4`, one race per node, and `race-carrier`, claimed
  by `user.bootstrap` before the first round, whose User answers the joins. All
  under the harness's E2E gate
- **driver** `script.py` — per node, with the node's token: makes twelve
  claims. A bootstrap contender is a User made from new BIP-39 words, claiming
  with `user.bootstrap` (words in the body). The join contender is the node
  joining the swarm of the carrier's User with `user.join`: it carries no body
  and waits for the User's answer, which `user.answer_request` on the carrier
  gives. `race1` and `race2` race twelve bootstraps, `race3` and `race4` one
  join and eleven bootstraps. Every claim query is opened first, so each op has
  passed its own `node already claimed` check and waits; the join's joiner has
  signed the carrier's proposal. Half a second later the bootstrap bodies go out
  together with the answer, and every claim reaches `claim()` on an unclaimed
  node. Each answer is recorded: won, refused with the node's text, a hang past
  30 s, or a transport error. Then a late claim reaches each node through each
  op; the driver reads the answer before it sends the body.
- **oracle** `verify.py` — per node, first from the node: the active contract
  in the tree store (`/mod/user/config/active_contract`) is a contender's, with
  the node as subject; the node's log announces exactly one activation
  (`hello, <user>!`), for that issuer; `user.info` reads `claimed` and the same
  contract by ObjectID; `apphost.list_tokens` holds a token for no claiming User
  but the issuer, and for the issuer only when it claimed through
  `user.bootstrap`; the oracle's own `user.bootstrap` is refused as
  `node already claimed` and leaves the active contract as it was. Then from the
  facts: exactly one contender won and it is that issuer; the eleven others
  were refused with `the node has an active contract` or `node already
  claimed`, none hung and none broke; both late claims were refused before the
  op read their body.

## Who issues a winning join

The carrier node holds the swarm manager role from its User, and a join for no
power beyond the member role is proposed and issued by that node, not by the
User (`proposeJoin`, `mod/user/src/join_filing.go`). The carrier's User answers
it with the node's signature, so the answer is `user.answer_request` as `node`,
the signer `lib/joinreq` reads from the proposal. A join that wins therefore
leaves the carrier node as the issuer of the active contract, rooted in the
User by the carrier's membership; the oracle wants the carrier node as the
join's issuer, and the node's `hello` line names the carrier's User, the root
of that chain.

## Why the rounds differ

A claim by bootstrap derives its key and signs the claim before it reaches
`claim()`, so the bootstraps of one round arrive spread over the derivation.
`race1` and `race2` race bootstraps alone. A join reaches `claim()` when the
carrier hands over the membership the User signed, after the answer; `race3`
and `race4` race it against the bootstraps. A node joins once, so a round holds
one join: a second call through the same carrier reattaches to the same
request.

## What it catches

Measured at `9f647ff1` on a Raspberry Pi host under load from other runs, with
rounds that raced another claim op, since removed, into the same `claim()` the
bootstraps and the join reach; the rounds have not been measured again:

| mutation of `claim()` | runs failed | rounds with more than one winner |
|-----------------------|-------------|----------------------------------|
| `mod.mu` not taken | 6 of 6 | 22 of 24 |
| the active-contract check removed | 3 of 3 | 12 of 12 |

Each failure is the oracle's node-side assertion, `the node activated N
contracts, want one`.

## Not checked

A losing bootstrap stores and indexes its User's key before `claim()` refuses
it (`mod/user/src/op_bootstrap.go`, `bootstrap`, by design: a repeat call with
the same words completes a claim that failed after the store). The oracle does
not count a loser's key as partial state. A join that lost leaves its request
fulfilled on the carrier, a membership of a node that refused it.

Run it alone: `./tests/run claim-race`.
