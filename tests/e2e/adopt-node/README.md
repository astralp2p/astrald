# adopt-node

Start: one-node → saves: two-nodes. The driver registers explicit loopback
endpoints on both nodes (no LAN discovery exists here), opens a direct tcp
link (strategies=basic), puts node2 in the User's swarm, and registers
node1/node2 dir aliases on both. node2 joins through node1 (`user.join`) and
node1 answers the request with its node key (`user.answer_request`); both calls are
`lib.swarm.admit`, the helper the swarm scenarios call to put a node in.

The oracle is the netsim adopt verifier ported, and it reads the facts of the
swarm, not the ops that built it: node1's contract is issued by the User, and
node2's by node1, which holds the manager role from `user.bootstrap` and so
issues the membership of a join for no power itself; node2's names node2 with
the member role alone; node1 lists node2 and node2
lists node1, each linked; node2 holds a live link back to node1; neither node
holds an expulsion.
