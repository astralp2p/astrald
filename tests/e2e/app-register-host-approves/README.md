# app-register-host-approves

A host with `register_self_approve` on approves its own app registration and
mints the app. A Privileged node of the same swarm holds the request and
approves nothing: no node approves another host's registration on its own,
whatever role it holds. It approves one only through `user.answer_request`.

- **env** node · **start** `adopt-node`'s world: node1 is the User's
  Privileged node, node2 a Member, linked · **saves** —
- **config** none: both nodes run the harness's config, which turns
  `register_self_approve` on (`lib/nodeconfig.py`).
- **driver** `script.py` — with no token, registers an app on node2 under a
  name and a nonce through `lib/registration.py`, and records the token.
- **oracle** `verify.py` — on node2, with node2's token: the token
  authenticates as its app; `user.swarm_requests` lists one registration
  request node2 filed under the name, `fulfilled`, holding the SHA-256 of the
  nonce. Then on node1 and on node2, with each node's token: once node1 holds
  the request and its result, and 5 s more, the SwarmState of each
  (`user.follow_swarm_state`, then `objects.load` per entry) holds an Approval
  of the request signed by node2 and none signed by node1, and one contract
  that names it, the hosted identity contract node2 issued the app.

## Why the approvers are read

A token proves that someone approved. Only the issuers of the Approvals in
SwarmState say the host decided and the Privileged node did not.

## Why node1's own set, and the wait

node1 writes its Approval into its own set first, so its set shows the
Approval with no sync to wait for. The oracle waits until node1 holds the
request and the result, the last entry the registration adds, so node1 has
read the request. node1 holds the swarm manager role, which lets it approve
any registration, and an approver's answer is not refused once the request
has its result. A node that approved others' registrations on its own would
write its Approval within the 5 s.

## Why the whole set is read

No op lists the answers of one request. The oracle reads every entry of each
set and keeps those that name the request.
