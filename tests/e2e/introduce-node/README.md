# introduce-node

A node claimed with the User's words, after the node that generated them is
gone, is not taken into the User's swarm by any push. Its membership is one no
peer holds, and every peer refuses it until it joins.

- **world** continues `introduce-node-setup`: `member`, `sibling` and
  `banned` joined `first`, the User expelled `banned`, and the world stopped
  `first`.
- **roster** `member`, `sibling`, `banned`, `replacement`.
- **driver** `script.py` — a manager claims the fresh `replacement` with the
  words `introduce-node-setup` recorded, and `replacement` knows `member`'s
  endpoint alone. As the User, it asks `replacement` for `user.introduce`.
  Then user.info across the link with each node's own token: from
  `replacement` of `member`, and from `member` of `replacement`. Last, it holds
  for 20 s, the time the push of a contract and the sync after it took.
- **oracle** `verify.py` — `first` is not in the session view; right after the
  claim no member lists `replacement` and `replacement` lists itself alone.
  `user.introduce` is refused, since the node has no such op. Both user.info
  answers are `not permitted`: SeeSwarm admits a member of the swarm asked, and
  neither node is a member of the other's. After the hold `member` and
  `sibling` list each other and `first`, `first` unlinked, hold the ban of
  `banned` and list nothing of `replacement`, which lists itself alone.

## Restoring from the words

`user.introduce` pushed the active contract of the claimed node to a member and
scheduled a sync, so a node restored from the words entered the swarm after
`first` was gone. A restored node now joins like any other node: it calls
`user.carry_join` on a member as the joiner, and the User's key, which it
holds, answers its own request. `TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest`
(`mod/user/src/join_restart_test.go`) proves that in process, with the
joiner's side of `user.carry_join` played by the test.

This scenario cannot go further: `user.join` refuses a claimed node, and no op
adds the carrier's entries to a claimed node's own SwarmState. It asserts what
holds meanwhile, that nothing but a join takes the node in. It gains the join
step when the restore has an op.
