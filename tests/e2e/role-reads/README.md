# role-reads

A trusted-member node and a manager node read the User's repository objects on
node1 and the swarm's roster; a plain member reads the roster and none of the
objects. The manager, and only the manager, reads node1's links.

- **after** `join-powers` (node1, node2, and `jp-trusted`, `jp-manager`,
  `jp-leaf`, `jp-adopted` in the User's swarm) · **destroys** `true` — it
  changes little (node1 holds one more object, and `jp-leaf` and node1 link),
  but a world that follows a destroyer holds destroyers only, and
  `chain-root-roles` continues this one.
- **roster** node1, node2, `jp-trusted`, `jp-manager`, `jp-leaf`.
- **driver** `script.py` — as the User, store a bait object in node1's local
  repository. Four askers (`jp-trusted`, `jp-manager`, `jp-leaf`, node2) send
  nine probes to node1 over the link (`target=node1`), each with its own node
  token. Record each outcome as `allowed`, `refused` or `reset`.
- **oracle** `verify.py` — each asker's allowed set is exactly its contract
  below, and every other probe reads as a refusal. `apphost.whoami` names each
  asker. The bait is still there and hashes to its ID, and the roster a
  trusted member and a manager read is the roster node1 holds.

## The contract

| asker | role | node1 answers |
|-------|------|---------------|
| `jp-trusted` | member, trusted member | `apphost.whoami`, `user.info`, `user.swarm_status`, `user.list_siblings`, `objects.read`, `objects.contains`, `objects.load` |
| `jp-manager` | member, manager | the same, and `nodes.links` |
| `jp-leaf`, node2 | member | `apphost.whoami` and the three roster reads |

`objects.repositories` is refused to all four.

Where each row comes from (`mod/user/src/authorizers.go`):

- `user.info`, `user.swarm_status` and `user.list_siblings` check
  `SeeSwarmAction`, which the member role answers, and every role answers for
  the member role (`ByRole[Manager, TrustedMember]`,
  `ByRole[TrustedMember, Member]`).
- `objects.read` and `objects.load` check `ReadObjectAction`, `objects.contains`
  checks `SearchObjectAction`; `ByRole[TrustedMember, ...]` answers both, and a
  manager holds the trusted-member role.
- `objects.repositories` checks `ListRepositoriesAction`, which only the User
  and the node itself hold (`mod/objects/src/authorizers.go`).
- `nodes.links` checks `SeeLinksAction`, which the manager role answers
  (`mod/nodes/src/authorizers.go`).

`swarm-authz-matrix` holds the plain member's refusal of the object reads and
of `nodes.links` for node2, and the stranger's rows. This test adds the roles
above the member and a second plain member (`jp-leaf`) that the manager
admitted, so a role that reads too much or too little shows in one of the four
rows.
