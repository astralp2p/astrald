# expel-authority

Who may call `user.expel`, what it refuses, and what a ban made twice does.

- **after** `adopt-node` (node1 the User's, node2 a member) ·
  **destroys** `true` — the test bans a node, and a ban cannot be lifted.
- **roster** node1, node2 and `ea-target`, a fresh node that joins through
  node1 and the User answers there, so there is a member to expel and node2
  stays in the swarm.
- **driver** `script.py` — `ea-target` joins through node1 and the User
  answers (`lib/swarm.py` `admit`), then five callers expel, each recorded
  with node1's roster and bans read after it: a token minted for a fresh app
  identity on node1, node1's own node token (the node the User claimed, which
  holds ManageSwarmAction), node2's node token on node2, the User's
  identity on node2 (a token minted there; node2 holds no User key), and the
  User on node1 naming the User. Then the User expels `ea-target` twice.
- **oracle** `verify.py` —
  - the three non-User callers read `not permitted`: AdminSwarm admits the
    User and every ManageSwarmAction holder but this node
    (`AuthorizeAdminSwarm`, `authorizers.go`), the app and node2, a Member,
    hold no ManageSwarmAction, and the holder clause leaves out the node it
    runs on, so the claimed node's own token is refused like any
    other node's;
  - the User on a node without the key reads `no signing scheme available`:
    the node holds the contract, so the call is authorized and fails when
    `Expel` signs through crypto. The `sign as issuer` prefix, which the auth
    module adds elsewhere (`mod/auth/src/signing.go`), does not appear here;
  - the User as subject reads `cannot expel the swarm user` (`Expel`);
  - after each, node1's roster and ban list equal the baseline;
  - the duplicate answers cleanly: the second call returns a signed ban, and
    node1 lists exactly one, the first (SwarmState keeps both expulsions, and
    `expulsionsOf` keeps the first of a pair), so the listed `expelled_at` is
    the first call's; node2 lists the same single ban and drops `ea-target`;
  - the oracle repeats three refusals itself, node1's node token among them.

Not tested: expelling the node the caller is on (self-expel), an open
operator question.

Docs: `user.expel.md` omits `cannot expel the swarm user` and the key
requirement; this test pins both.
