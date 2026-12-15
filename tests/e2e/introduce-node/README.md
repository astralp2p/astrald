# introduce-node

A node claimed with the User's words, after the node that generated them is
gone, stays out of the User's swarm until its membership reaches a member. Its
membership is one no peer holds, and every peer refuses it until
`user.introduce` sends that membership in `user.exchange_membership`. The
User's `user.introduce` on the restored node takes it in through SwarmState and
pushes nothing.

- **world** continues `introduce-node-setup`: `member`, `sibling` and
  `banned` joined `first`, the User expelled `banned`, and the world stopped
  `first`.
- **roster** `member`, `sibling`, `banned`, `replacement`.
- **driver** `script.py` — a manager claims the fresh `replacement` with the
  words `introduce-node-setup` recorded, and `replacement` knows `member`'s
  endpoint alone. Then user.info across the link with each node's own token:
  from `replacement` of `member`, and from `member` of `replacement`. With the
  logs of `member`, `sibling` and `replacement` tapped, it asks
  `user.introduce` of `member` as the User on `replacement`
  (`lib/swarm.py` `introduce`), waits until the three list the same four nodes
  and `replacement` holds the ban of `banned`, and asks for the introductions
  that must be refused: of `replacement` itself, of the User, of the expelled
  `banned`, and of `sibling` as `member`, whose query reaches `replacement`
  over the link.
- **oracle** `verify.py` — `first` is not in the session view; right after the
  claim no member lists `replacement` and `replacement` lists itself alone.
  Both user.info answers are `not permitted`: SeeSwarm admits a member of the
  swarm asked, and neither node is a member of the other's. The introduction of
  `member` is acked, and afterwards `member`, `sibling` and `replacement` each
  list the same four nodes, themselves, the others and `first`, `first`
  unlinked, never `banned`, and each holds the ban of `banned`. `member` and
  `replacement` hold each other's membership as an entry of their own
  SwarmState. No tapped node logged a `mod.auth.signed_contract` that
  `objects.push` received or rejected, and each tap saw its node's log whole.
  The four refusals read as their own guards: `cannot introduce to self` for
  `replacement` and for the User, `identity expelled from swarm` for `banned`,
  and `origin not allowed: network` for the query `member` sends as itself.

## Restoring from the words

`user.introduce` pushed the active contract of the claimed node to a member and
scheduled a sync, so a node restored from the words entered the swarm after
`first` was gone. It pushes nothing now. Asked on the restored node for a
member, it exchanges memberships with the member (`user.exchange_membership`):
it sends the restored node's membership, which the member admits because the
User's key signed it, and adds the membership the member answers.
`TestIntroduceTakesInNodeClaimedAgainWithTheWords`
(`mod/user/src/introduce_node_test.go`) proves that in process, and this
scenario proves it across daemons. The introduction runs as the User on
`replacement`, the node that holds the User's key.

A restored node needs no join: its claim is its membership, signed with the
User's key it holds. When it asks a member to carry its join (`user.carry_join`) and
answers the request with that key, the answer is refused with `node is already a swarm
member`. `TestRestoredFromWordsNodeIsRefusedASecondMembership`
(`mod/user/src/join_restart_test.go`) proves that in process, with the
joiner's side of `user.carry_join` played by the test. This scenario has no
join step, because `user.join` refuses a claimed node.
