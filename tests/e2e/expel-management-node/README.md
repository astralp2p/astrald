# expel-management-node

An expelled Privileged node holds a valid membership and still gets every
swarm call refused. A claimed node's own token adopts and expels nothing:
AdminSwarm is the User's alone.

- **after** none · **destroys** `true` — the test bans a node, and a ban
  cannot be lifted. It runs in a world of its own, over three fresh nodes.
- **roster** `emn1`, `emn2`, `emn3`. The driver makes one User from new words
  and claims `emn1` and `emn2` for it with `user.bootstrap`, so each holds a
  Privileged membership the User's key signed, which carries its tier permit
  and no AdminSwarm. `emn2` offers its membership to `emn1`, which indexes
  it. `emn1`'s node token asks `user.adopt` of `emn3` and is refused; then
  the User on `emn1` adopts `emn3`, a plain member.
- **driver** `script.py` — with a token `emn1` mints for `emn2`'s identity, the
  controls (`user.list_expelled`, `user.list_siblings`, `user.expel` naming the
  User); then the User on `emn1` expels `emn2`; then the same three calls and
  `user.expel` naming `emn3`, with `emn1`'s roster and bans read after each.
- **oracle** `verify.py` — `emn1`'s node token reads `not permitted` for
  `user.adopt`, and `emn3` stays out of the roster until the User adopts it;
  the two read controls are answered, and the `user.expel` control reads
  `not permitted`, since a Privileged member holds no AdminSwarm; after the
  ban each call reads `not permitted`; `emn1`'s roster is `emn1` and `emn3`
  and its one ban names `emn2` after every call; the oracle repeats the calls
  itself, and has `emn1`'s node token try to expel `emn3`, which reads
  `not permitted`.

Why a local token and not `emn2`'s own link: the token is `emn2` as far as
`emn1`'s authorizers can tell, and no ban answer from `emn2` can close a link
under the calls. A direct call from `emn2` would race that answer.

After the ban two checks refuse `emn2`'s reads though its membership is still
valid: the member set leaves out an expelled subject (`activeNodes`,
`mod/user/src/contracts.go`), so `AuthorizeSeeSwarm` no longer names it, and
the user module registers `isBanned` as a veto the auth module asks at every
level of a walk (`mod/auth/src/authorize.go`). `user.expel` is refused before
and after the ban: `AuthorizeAdminSwarm` admits the User alone.

Not tested: paths that never call `Authorize` while the expelled node is still
linked (`dir.resolve`, `user.contract`, a hosted app); that is a separate
ticket.
