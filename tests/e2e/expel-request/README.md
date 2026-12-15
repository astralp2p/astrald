# expel-request

node2, a member, files a request to expel node3, and the User approves it
on node1. The request and its answer travel through SwarmState: node1 pulls
the request from node2, the User's approval signs the Expulsion that names
it, node2 pulls the Expulsion and its call ends with it, and node3 learns
its ban and leaves the swarm.

- **after** `swarm-roster-sync` (node1, node2, node3 in the User's swarm) ·
  **destroys** `true`: a ban cannot be lifted.
- **driver** `script.py`: node2 calls `user.file_expel_request` for node3
  with its own token and stays connected. node1's `user.swarm_requests`,
  read with the User token, lists the open request; the User approves it on
  node1 with `user.answer_request`, naming `as=user`. The driver records the request's entry
  ID, the approval's answer and every envelope of node2's call.
- **oracle** `verify.py`, by its own reads:
  - node2's call answered the request's entry ID first and ended with the
    User's Expulsion of node3 naming the request as `RequestID`, then eos;
    node1's approval answered the same Expulsion;
  - node1's `user.swarm_requests` lists the request, filed by node2 to expel
    node3, as `fulfilled`;
  - node1's and node2's SwarmState hold that Expulsion
    (`lib/swarmstate.py`);
  - node3 reads itself `unclaimed` within 30 s, and its log holds `leaving
    the swarm: this node is expelled` (`leaveSwarm`). node1 was linked with
    node3, so its store's hook pushed the ban to node3.

Design: https://wiki.satforge.dev/doc/expel-through-swarmstate-12-Wlm9X7JYrI.
