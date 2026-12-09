# join-via-member

A node joins a User's swarm through a member that does not hold the User's
key. The member carries the request but cannot complete it: nothing joins, and
nothing is left behind, until the User answers on the node that holds the key.
Then the node is admitted into a roster every node agrees on.

- **after** `adopt-node` (node1 holds the User's key and a contract; node2 is
  a member holding only its contract) · **nodes** node1, node2 and
  `jvm-latecomer`, a fresh node no other test uses · **destroys** `true` — the
  swarm others rely on now holds a third node, and `swarm-roster-sync` and
  `swarm-member-restart` compare exact rosters, so no test may follow this one
  in its world. It sits after `swarm-member-restart` in `main.suite` so every
  sibling keeps the shared world, and the planner replays `bootstrap-user-
  software-key → adopt-node` for it in a world of its own.
- **driver** `script.py` — the latecomer learns node1's and node2's
  endpoints, node1 learns the latecomer's, node2 is told nothing. The
  latecomer calls `user.join` through node2 and leaves after 8 s, the call
  unanswered. The User then answers on node2, with a token the driver mints
  there, and the driver records the refusal. It records the latecomer's
  `user.info` state, node1's and node2's `user.swarm_status` and node2's join
  requests of the latecomer. Last, the latecomer calls `user.join` through node2
  again while the User answers on node1 (`lib/joinreq.py`, `admit`).
- **oracle** `verify.py` — the first join did not end, and the User's answer on
  node2 was refused with the text a signing gives when the issuer's key is not
  held (`no signing scheme available for key`); while the request waited the
  latecomer was `fresh`, node1's and node2's rosters held exactly node1 and
  node2, and node2 listed one request of the latecomer, open; the second join
  ended with a membership issued by the User to the latecomer. On each node's
  own token, within 30 s, the latecomer is `claimed` by the same User, and
  `user.swarm_status` lists exactly node1, node2 and the latecomer, with
  `user.list_siblings` and the linked members exactly the other two.

`user.join` is the latecomer's request: node2 files it in the swarm state and
proposes the membership, the latecomer signs the proposal with its node key and
waits. The request reaches node1 through the sync. The User's answer on node1
signs the membership with the User's key, the signature reaches node2, and
node2 hands the membership over to the latecomer, which claims itself with it.
The answer on node2 fails at the signing, before anything is written, so the
oracle can hold "no debris" to a fresh latecomer and unchanged rosters. The
match is on the start of the refusal, not the sentence after it, which names the
key and the ways to hold one.

astral-docs `user-and-swarm.md` says any node of the swarm brings in new
nodes; only a node that holds the User's key can sign as the issuer, and this
test pins what astrald does.
