# app-register-privileged-approves

A Member host whose `register_self_approve` is off, its default, has no power
over its own app registration. It files the request and waits; a ManageSwarm
node approves, and the host mints the app (held decision S7).

- **env** node · **start** `adopt-node`'s world: node1 is the User's
  ManageSwarm node, node2 a Member, linked · **saves** —
- **config** none: node2 runs the harness's config, which leaves
  `register_self_approve` off as a released node does (`lib/nodeconfig.py`).
- **driver** `script.py` — with no token, registers an app on node2 under a
  name and a nonce through `lib/registration.py`, and records the token.
- **oracle** `verify.py` — on node2, with node2's token: the token
  authenticates as its app; `user.swarm_requests` lists one registration
  request node2 filed under the name, `fulfilled`, holding the SHA-256 of the
  nonce; SwarmState (`user.follow_swarm_state`, then
  `user.read_swarm_state_entry` per entry) holds an Approval of that request
  signed by node1, none signed by node2, and one contract that names it, the
  hosted_app contract node2 issued the app.

## Why the approvers are read

A token proves that someone approved. node2 with the switch on would approve
its own request too, and the token would read the same. Only the issuers of
the Approvals in SwarmState say the ManageSwarm node decided and the Member did
not. Another ManageSwarm node of the swarm may approve as well, so the oracle
asks for node1's Approval and for none of node2's, not for node1's alone.

## Why the whole set is read

No op lists the answers of one request. The oracle reads every entry of
node2's SwarmState and keeps those that name the request.
