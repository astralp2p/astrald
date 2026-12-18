# expel-management-node

An expelled manager node holds a valid membership and still gets every swarm
call refused. A claimed node's own key approves no join for `manage_swarm`
and its token expels nothing: approving such a join and
`mod.user.expel_node_action` are the User's alone.

- **after** none · **destroys** `true` — the test bans a node, and a ban
  cannot be lifted. It runs in a world of its own, over three fresh nodes.
- **roster** `emn1`, `emn2`, `emn3`. The driver makes one User from new words
  and claims `emn1` for it with `user.bootstrap`, so `emn1` holds the User's
  key. `emn2` joins through `emn1` with the `manage_swarm` power, and the
  User answers on `emn1` (`lib/swarm.py` `admit`): `emn2` holds a Membership
  the User's key signed, which carries the member and manager roles
  (`mod.user.swarm_member_role`, `mod.user.swarm_manager_role`) and nothing
  more. `emn3` joins the same way, with `manage_swarm` too, after `emn1`'s
  node token tried to answer its join as the node (`as=node`) and was
  refused. Why `manage_swarm`:
  `emn1` holds the manager role from `user.bootstrap`, so it issues the
  membership of a join for no power itself and its node token answers that
  one (`proposeJoin`, `mod/user/src/join_filing.go`); a join for
  `manage_swarm` is the User's. Why `as=node`: `emn1` holds the User's key, and
  `user.answer_request` admits the local node's token as the User's signer
  too (`as=user`), which signs with the User's key.
- **driver** `script.py` — with a token `emn1` mints for `emn2`'s identity, the
  controls (`user.list_expelled`, `user.list_siblings`, `user.expel` naming the
  User); then the User on `emn1` expels `emn2`; then the same three calls and
  `user.expel` naming `emn3`, with `emn1`'s roster and bans read after each.
- **oracle** `verify.py` — `emn2`'s membership carries the member and manager
  roles alone; `emn1`'s node token reads `no power` for the answer of `emn3`'s
  join for `manage_swarm` as the node, and `emn3` stays out of the roster until the User
  answers it; the two read controls are answered, and the `user.expel` control
  reads `not permitted`, since a manager holds no `mod.user.expel_node_action`; after the
  ban each call reads `not permitted`; `emn1`'s roster is `emn1` and `emn3` and
  its one ban names `emn2` after every call; the oracle repeats the calls
  itself, and has `emn1`'s node token try to expel `emn3`, which reads `not
  permitted`.

Why a local token and not `emn2`'s own link: the token is `emn2` as far as
`emn1`'s authorizers can tell, and no ban answer from `emn2` can close a link
under the calls. A direct call from `emn2` would race that answer.

After the ban two checks refuse `emn2`'s reads though its membership is still
valid: the member set leaves out an expelled subject (`activeNodes`,
`mod/user/src/contracts.go`), so no member role answers
`mod.user.see_swarm_action` for it, and the user module registers `isBanned`
as a veto the auth module asks at every level of a walk
(`mod/auth/src/authorize.go`). `user.expel` is refused before and after the
ban: `mod.user.expel_node_action` admits the User alone.

Not tested: paths that never call `Authorize` while the expelled node is still
linked (`dir.resolve`, `user.contract`, a hosted app); that is a separate
ticket.
