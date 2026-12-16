# relay-contract-reindex-after-expel

A node that rebuilds its auth index from its repository does not bring back
the app contract of a host the User expelled.

- **after** `adopt-node` (node1 and node2 in the User's swarm) ·
  **destroys** `true` — the User expels node2 · **restart** `node1`.
- **driver** `script.py` — node2 registers an app, and node1 names node2 as
  its host; node1 registers an app of its own; the User expels node2 on node1.
- **while_down** `while_down.py` — with node1 stopped, empties node1's auth
  index (`auth__contracts`, `auth__contract_permits` in `data/astrald.db`); the
  contracts stay in node1's repository and the expulsion in its SwarmState.
- **oracle** `verify.py` — within 30 s of the start: `apphost.hosts` on node1
  names node1 for node1's own app, and names no host for node2's app.

At start-up the auth indexer reads every contract in the repository, and the
user module every contract in SwarmState; both index it through
`Auth.IndexContract`, which runs the user module's admitter first (astrald
`mod/auth/src/contracts.go`, `mod/user/src/deps.go`). The admitter
(`admitToIndex`, `mod/user/src/relay_admission.go`) refuses a hosted_app
contract whose subject is this node, the User or a member, and nothing more:
the rebuilt index holds node2's hosted_app contract again. Every reader keeps
only the issuers that are this node or a current swarm member (astral-docs
`topics/app-routing.md`, Reach), so `apphost.hosts` names no host for node2's
app.

The driver records what `apphost.hosts` on node1 answered for node2's app
after the expulsion and before the wipe. The index row outlives the
expulsion until a rebuild; that is outside this test.
