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
  introduction as the User. Last, user.info as the User through a direct
  User session on `member`, with a User token `member` mints, and on
  `replacement`. No node relays with the User as caller, so the User asks
  each node directly.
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

`sibling` lists `replacement` only after `replacement` linked to it and
pushed its contract: `member` forwards no contract it receives, so the
oracle's view of `sibling` proves the sync beyond the introduced node.
