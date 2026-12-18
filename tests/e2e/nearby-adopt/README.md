# nearby-adopt

An unowned node on the LAN is listed by a User's node, which names it by the
alias its nearby status carries, and joins that node's swarm through nearby
alone: nothing gives either node an endpoint or an alias.

**UNVERIFIED LOCALLY.** This scenario runs only in the Linux VM lab, and its
join the User answers (`user.join`, `user.answer_request`) has not been run
there. Expect red until the operator runs the nearby suite.

- **roster** `node1`, `node2` · a VM world (`ops = ["noop"]`): nearby needs a
  LAN, and a local world has none.
- **driver** `script.py`: claims `node1` for a User with generated words,
  scans from `node1`, and waits for `node1`'s `nearby.list` to carry a status
  of `node2` newer than the scan. It reads `node2`'s alias from that status's
  public profile, and resolves `.<alias>` and `node2`'s endpoints on `node1`.
  Then `node2` calls `user.join` through `node1` and the User answers the
  request on `node1` (`lib.swarm.admit`).
- **oracle** `verify.py`: the status names `node2` and no user, carries the
  `adoptable` flag and no stealth hint, and ends with its proof; `.<alias>`
  resolved to `node2`; every endpoint `node1` found for `node2` sits at
  `node2`'s LAN address, `tcp :1791` and `kcp :1792` among them; the
  membership the join returned is `node1`'s and names `node2`, `node2` holds
  it, and each node lists the other linked. Why `node1`'s: `node1` holds the
  manager role from `user.bootstrap`, so it issues the membership of a join
  for no power itself (`proposeJoin`, `mod/user/src/join_filing.go`).

The endpoints are read before the join, when nearby is the only place `node1`
could have found them; after it, the link adds endpoints of its own. `node1`
broadcasts Stealth, so `node2` finds it with the stealth hint `user.join`
recognises under `node1`'s identity (`mod/user/src/op_join.go`).

The User's token is a fact because `nearby-stealth-meet` and `nearby-join`
answer the reflector's join on `node1` with it.
