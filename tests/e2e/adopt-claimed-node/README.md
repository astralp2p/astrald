# adopt-claimed-node

A node that already belongs to a User refuses another User's adoption, and
stays where it was.

- **after** `adopt-claimed-node-setup` (User B owns `acn-b1` and `acn-b2`,
  beside the first User's node1 and node2) · **no destroys** — a refused
  adoption changes no node's state, and `acn-b1` and `acn-b2` are this pair's
  own nodes that no other test names, so the shared world keeps serving its
  siblings. The pair continues `main.suite`'s shared world after
  `object-store-peer`'s observers; only one non-destroying test per parent
  continues a world, and `adopt-node`'s is `object-store-peer`
  (`selftest/test_plan.py`, one world per destroyer).
- **roster** `node1`, `acn-b1`, `acn-b2`.
- **driver** `script.py` — node1 and `acn-b2` learn each other's endpoint;
  the first User calls `user.adopt` on node1 for `acn-b2` (`lib.swarm.adopt`).
  The answer's text is the fact `acn_adopt_outcome`.
- **oracle** `verify.py` — the adoption was refused as `node already claimed`
  (below); `acn-b2` is still `claimed` in B's swarm, under `acn-b1`, holds
  the contract id the setup recorded, and lists `acn-b1`, never node1; User B's roster on
  `acn-b1` still lists `acn-b2`; the first User's roster on node1 does not,
  and node1 holds no join request of `acn-b2`.

## The refusal

`user.adopt` (`OpAdopt`, `mod/user/src/op_adopt.go`) asks `acn-b2`, as node1,
to run `user.join` through node1. `OpJoin` (`admitJoin`) admits that
invitation only while the node is unclaimed, and answers `user.ErrAlreadyClaimed`
("node already claimed") while it holds an active contract, before it calls
`user.carry_join` on node1, so node1 never sees a request. The refusal is the
node's: node1 holds no membership of `acn-b2`, so `user.adopt` does not refuse
a member first, as it does in `swarm-adopt`.
