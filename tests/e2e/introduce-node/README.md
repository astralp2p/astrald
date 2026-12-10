# introduce-node

A node claimed with the User's words, after the node that generated them is
gone, stays out of the User's swarm until its membership reaches a member. Its
membership is one no peer holds, and every peer refuses it until it joins or
`user.introduce` presents that membership.

- **world** continues `introduce-node-setup`: `member`, `sibling` and
  `banned` joined `first`, the User expelled `banned`, and the world stopped
  `first`.
- **roster** `member`, `sibling`, `banned`, `replacement`.
- **driver** `script.py` — a manager claims the fresh `replacement` with the
  words `introduce-node-setup` recorded, and `replacement` knows `member`'s
  endpoint alone. Then user.info across the link with each node's own token:
  from `replacement` of `member`, and from `member` of `replacement`.
- **oracle** `verify.py` — `first` is not in the session view; right after the
  claim no member lists `replacement` and `replacement` lists itself alone.
  Both user.info answers are `not permitted`: SeeSwarm admits a member of the
  swarm asked, and neither node is a member of the other's. Afterwards
  `member` and `sibling` list each other and `first`, `first` unlinked, hold
  the ban of `banned` and list nothing of `replacement`, which lists itself
  alone.

## Restoring from the words

`user.introduce` pushed the active contract of the claimed node to a member and
scheduled a sync, so a node restored from the words entered the swarm after
`first` was gone. It pushes nothing now. Asked on the restored node for a
member, it reads the member's SwarmState and presents the restored node's
membership first, and the member admits that membership because the User's key
signed it. `TestIntroduceTakesInNodeClaimedAgainWithTheWords`
(`mod/user/src/introduce_node_test.go`) proves that in process.

A restored node also joins like any other node: it calls `user.carry_join` on a
member as the joiner, and the User's key, which it holds, answers its own
request. `TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest`
(`mod/user/src/join_restart_test.go`) proves that in process, with the
joiner's side of `user.carry_join` played by the test.

This scenario has no join step, because `user.join` refuses a claimed node, and
it does not call `user.introduce` yet. It asserts what holds until a join or an
introduction runs: no member admits the node on its own. The scenario gains the
introduce step in a later change.
