# expel-management-node

An expelled ManageSwarm node holds a valid Membership and still gets every
swarm call refused. Before the ban, AdminSwarm admits it as a
ManageSwarmAction holder (c9_addnodes). A claimed node's own token answers no
join and expels nothing, though its claim gives it ManageSwarmAction: the
holder clauses leave this node out.

- **after** none · **destroys** `true` — the test bans a node, and a ban
  cannot be lifted. It runs in a world of its own, over three fresh nodes.
- **roster** `emn1`, `emn2`, `emn3`. The driver makes one User from new words
  and claims `emn1` for it with `user.bootstrap`, so `emn1` holds the User's
  key. `emn2` claims itself from the same words, which gives it the three
  contracts of a claim the User's key signed (a Membership, a
  ManageSwarmAction and a ManageUserDataAction contract), and the User on
  `emn1` introduces it (`lib/swarm.py` `introduce`). `emn3` joins through
  `emn1` as a plain member, the User answering on `emn1` (`lib/swarm.py`
  `admit`), after `emn1`'s node token tried to answer its join and was
  refused.
- **driver** `script.py` — with a token `emn1` mints for `emn2`'s identity, the
  controls (`user.list_expelled`, `user.list_siblings`, `user.expel` naming the
  User); then the User on `emn1` expels `emn2`; then the same three calls and
  `user.expel` naming `emn3`, with `emn1`'s roster and bans read after each.
- **oracle** `verify.py` — `emn1` holds the three contracts of `emn2`'s
  claim, one permit each; `emn1`'s node token reads `no power` for the answer
  of `emn3`'s join, and `emn3` stays out of the roster until the User answers
  it; the two read controls are answered, and the `user.expel` control naming
  the User reads `cannot expel the swarm user`: AdminSwarm admits the holder,
  and `Expel` refuses the User as its subject; after the ban each
  call reads `not permitted`; `emn1`'s roster is `emn1` and `emn3` and its one
  ban names `emn2` after every call; the oracle repeats the calls itself, and
  has `emn1`'s node token try to expel `emn3`, which reads `not permitted`.

Why a restore from the words: no op gives a member a management contract
after it joined (`user.grant`: pending operator decision), so a claim is the
one way a node holds ManageSwarmAction. It also puts the User's key on
`emn2`; every call goes out with a token for `emn2`'s node identity, never as
the User.

Why a local token and not `emn2`'s own link: the token is `emn2` as far as
`emn1`'s authorizers can tell, and no ban answer from `emn2` can close a link
under the calls. A direct call from `emn2` would race that answer.

After the ban two checks refuse `emn2`'s reads though its membership is still
valid: the member set leaves out an expelled subject (`activeNodes`,
`mod/user/src/contracts.go`), so `AuthorizeSeeSwarm` no longer names it, and
the user module registers `isBanned` as a veto the auth module asks at every
level of a walk (`mod/auth/src/authorize.go`). `user.expel` passes
`AuthorizeAdminSwarm` before the ban, which admits the User and every
ManageSwarmAction holder but this node, and is refused after it. An
Expulsion is signed with the User's key either way (a ManageSwarm holder's
expel: pending operator decision).

Not tested: paths that never call `Authorize` while the expelled node is still
linked (`dir.resolve`, `user.contract`, a hosted app); that is a separate
ticket.
