# introduce-node

A node claimed with the User's words joins the User's swarm through
`user.introduce`, after the node that generated the words is gone.

- **world** continues `introduce-node-setup`: `member`, `sibling` and
  `banned` joined `first`, the User expelled `banned`, and the world stopped
  `first`.
- **roster** `member`, `sibling`, `banned`, `replacement`.
- **driver** `script.py` — a manager claims the fresh `replacement` with the
  words `introduce-node-setup` recorded, and `replacement` knows `member`'s
  endpoint alone. As the User, `replacement` introduces itself to `member`.
  Probes: the op without a token, from `sibling`'s node token, naming
  `replacement` itself, with `replacement`'s own node token, and a second
  introduction as the User. Last, user.info across the link with each node's
  own token: from `replacement` of `member`, and from `member` of
  `replacement`.
- **oracle** `verify.py` — `first` is not in the session view; before the
  introduction no member lists `replacement` and `replacement` lists itself
  alone; afterwards `member`, `sibling` and `replacement` list each other,
  never `banned`, with the aliases each gives itself, list `first` unlinked,
  and each holds the ban. Both user.info answers carry the contract of the
  node asked, signed by the User. The token-less query is denied by the
  gate; the joined node's token and `replacement`'s own node token are not
  permitted, since AdminSwarm is the User's alone and the Privileged
  membership `user.bootstrap` gives `replacement` carries none; naming the
  node itself answers `cannot introduce to self`; and the second
  introduction as the User answers `ack`.

Changed assertion: user.info across the link used to be asked as the User, with
the User's token on `replacement` and a User token `member` minted, and
`member` and `replacement` answered a swarm node relaying for the User.
Relaying as the User ends for every tier, so each node asks as itself with its
own token, and SeeSwarm admits it once the introduction has made it a member.
Both answers still carry the contract of the node asked, signed by the User.

`sibling` lists `replacement` only after `replacement` linked to it and
pushed its contract: `member` forwards no contract it receives, so the
oracle's view of `sibling` proves the sync beyond the introduced node.

## Restoring without `user.introduce`

The setup (`introduce-node-setup`) builds its swarm by join and answer. This
scenario still introduces the replacement with `user.introduce`, the one op
here that the join does not replace: `replacement` holds a membership from
`user.bootstrap`, so `user.join` refuses it as already claimed, and no op adds
the carrier's entries to a claimed node's own SwarmState, which the answer of
the User on `replacement` needs. The in-process test
`TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest`
(`mod/user/src/join_restart_test.go`) plays the joiner's side of
`user.carry_join` itself. The scenario changes when the restore has an op.
