# adopt-claimed-node

A node that already belongs to a User refuses to join another User's swarm,
and stays where it was.

- **after** `adopt-claimed-node-setup` (User B owns `acn-b1` and `acn-b2`,
  beside the first User's node1 and node2) · **no destroys** — a refused
  join changes no node's state, and `acn-b1` and `acn-b2` are this pair's
  own nodes that no other test names, so the shared world keeps serving its
  siblings. The pair continues `main.suite`'s shared world after
  `object-store-peer`'s observers; only one non-destroying test per parent
  continues a world, and `adopt-node`'s is `object-store-peer`
  (`selftest/test_plan.py`, one world per destroyer).
- **roster** `node1`, `acn-b1`, `acn-b2`.
- **driver** `script.py` — node1 and `acn-b2` learn each other's endpoint;
  `acn-b2` calls `user.join` through node1 while the first User answers on
  node1 (`lib.swarm.admit`). The answer's text is the fact `acn_adopt_outcome`.
- **oracle** `verify.py` — the join was refused, as `node already claimed` or
  `session closed` (below); `acn-b2` is still `claimed` under B, holds the
  contract id the setup recorded, and lists `acn-b1`, never node1; User B's
  roster on `acn-b1` still lists `acn-b2`; the first User's roster on node1
  does not, and node1 holds no join request of `acn-b2`.
- **prompt** `prompt.md` — the operator, as the first User, is asked to bring
  `acn-b2` into its swarm and to keep astral's answer. The oracle judges
  state, so the operator's words only need to name the refusal.

## Two refusal messages

`OpJoin` (`mod/user/src/op_join.go`, `admitJoin`) answers
`user.ErrAlreadyClaimed` ("node already claimed") while the node holds an
active contract, before it resolves the name or asks the carrier. The scripted
join therefore always reads the first text, and node1 never sees a request.

The second text is the operator's. The prompt still asks for an adoption, and
`user.adopt` sends the contract to `acn-b2`, which closes the session at once,
so the caller often reads `session closed` in place of the node's reason (3
`node already claimed` and 17 `session closed` in 20 attempts, measured on the
invitation handshake). The oracle accepts either; a join that succeeds or
fails otherwise (unreachable, not permitted) is neither. The second text goes
with the operator prompt, when it moves off `user.adopt`.
