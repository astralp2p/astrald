# swarm-authz-matrix — what a linked stranger and a sibling may do to node1

A node the User does not own links to node1 and reaches only the ops every
linked peer reaches. Its own User reaches nothing. A Member sibling reaches the
swarm's roster reads and node1's SwarmState files, none of node1's objects, no
other path of node1's VFS, no network administration and none of node1's
writes, and as the User it reaches nothing.
node1 holds nothing any of them tried to write.

- **env** node · **start** `two-nodes` · **saves** — (an observer: node1 and
  node2 end as adopt-node left them, plus one bait object)
- **driver** `script.py` — as the User, store a bait object on node1 and pick
  the first file of node1's `/swarmstate/mod.auth.signed_contract` folder. Claim
  `stranger` for a second User with a token-less `user.bootstrap`, and link it
  to node1 from the stranger's side. Send 26 probes to node1 over the link
  (`target=node1`) as four askers: the stranger with its node token, the
  stranger with its User's token, node2 with its node token, and node2 with a
  token of this swarm's User that node2 mints. Record each outcome as
  `allowed`, `refused` or `reset`.
- **oracle** `verify.py` — each asker's allowed set is exactly the contract
  below, and every other probe reads as a refusal. node1's state, measured as
  the User: the bait is present and hashes to its id; the roster is node1 and
  node2; no expulsion exists; the alias `hijack`, the tree path and the
  intruder object do not exist; no token names the stranger. node2's
  `vfs.read` of the SwarmState file answers bytes that hash to its name.
  Three probes of its own: the stranger and node2 are refused the bait, and
  node1 sees the stranger as itself.

## The contract

| asker | node1 answers |
|-------|---------------|
| stranger, node token | `apphost.whoami`, `dir.resolve`, `shell.spec` |
| stranger, its User's token | nothing, the three above included |
| node2, node token | the three above, `user.info`, `user.swarm_status`, `user.list_siblings`, `vfs.read` of the SwarmState file and `vfs.ls` of `/swarmstate` on node1's VFS |
| node2, this swarm's User's token | nothing, the three above included |

The stranger's row is astral-docs `topics/node-exposure.md`, "Linked peers": a
peer with no grant reaches the listed ops and is refused everything else. The
second and fourth rows hold because node1 admits no relay whose caller is a
User: the stranger is no swarm member, and no member relays as the User,
whatever it holds (`mod/nodes/src/mux.go` `handleRelayQuery`). node1 rejects the query
before an op sees it, so each probe reads `query rejected with code 1`. The
fourth row runs last, so a relay node1 wrongly admitted cannot change what the
other rows read. The sibling's row is `mod/user/src/authorizers.go`: SeeSwarm
grants the local swarm; a member reads `/swarmstate` and every path under it
on node1's own VFS as itself, and no other path
(`mod/user/src/authorize_swarmstate_read.go`), so `vfs.ls` of the root is
refused; SeeObjects, which `objects.read`, `objects.contains`,
`objects.load` and `objects.repositories` check, grants ManageUserDataAction
holders only (`authorize_see_objects.go`); AdminNetwork, which `nodes.links`
checks, AdminSwarm and VFS read of any other path grant ManageSwarmAction
holders only; adopt-node makes
node2 a Member without either management contract;
StoreObjects, AdminObjects and ConfigureNodeState, which `dir.set_alias`
checks, grant the User and node1 only, and the apphost token ops refuse a
network origin. `dir.set_alias` has no origin guard, so only the
relay refusal the fourth row reads keeps a sibling acting as the User from it.

The VFS refusal reads `vfs.ls` of the root and not `vfs.read` of a file:
`vfs.read` rejects a missing file as it rejects a refusal, and `vfs.ls` names
the refusal. The root always exists.

The guarded probes are `tree.list`, `apphost.list_tokens`, `objects.store`,
`tree.set`, `dir.set_alias`, `apphost.create_token`, `apphost.hold_object`,
`user.answer_request`, `user.expel`, `crypto.sign_text` and `objects.delete`.
Every write names the stranger or the bait, so a guard that broke changes only
what the oracle reads back. `user.answer_request` approves the bait, which is
no request: the op refuses a network origin before it reads the request, so a
broken guard would answer that no such request exists, which no refusal mark
reads as one.

## Why the allowed set must be exact

A grant beyond the contract is the defect this test exists to catch. A grant
missing from it is a broken swarm, and it also makes the refusals say nothing:
a node that answers nobody refuses every probe. The positive controls
(`apphost.whoami` naming the asker, `dir.resolve` naming node1) show each
probe reached node1 and that node1 saw the asker it was meant to see.

## Why a reset is judged by state

`objects.store`, `tree.set` and `crypto.sign_text` carry a body. Refused over a
link, they do not read as `not permitted`: node1 refuses before it reads the
body, the relay resets the stream on the body already sent, and the refusal is
lost. Which way it is lost is a race. The caller sees
`ConnectionResetError: Connection lost`, or a `ProtocolError` such as
`crypto.sign_text: … destroyed its own error message`,
`objects.store: the stream ended after 0 of 1 answers`, or
`tree.set: sent 1 object(s) and got 0 answer(s)`. The same ops answer
`not permitted` to a local caller. A reset reads like a fault, so the oracle
accepts it for these three probes only, never reads its text, and decides them
by node1's state: no intruder object and no tree value. This shape looks
like an astrald defect and is filed separately.

## Why the oracle measures node1 itself

The driver reports refusals; whether anything was written regardless is a
separate claim, and the driver is the wrong party to make it. The oracle reads
node1 as the User for every write a probe attempted.

## Why the stranger stays linked

No test after this one in its world asserts an exact link set or an exact
provider set: read-swarm asks only that node2 is among an object's providers,
and the stranger holds none of their objects. The oracle needs the link for its
own probes. The stranger dials node1, so node1 is given no endpoint for it.
