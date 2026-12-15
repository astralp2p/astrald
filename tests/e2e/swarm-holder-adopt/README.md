# swarm-holder-adopt — a ManageSwarm holder brings a node in with its node key

A node that holds ManageSwarmAction brings a fresh node into the swarm with
`user.adopt` called by its own node token: it issues the Membership with its
node key, and no signature of the User's key is made. Every member counts the
new node. A member that carries its own join through the holder gets its own
Membership from the User back, and an app or a caller over the link adopts
nothing. Once the User expels the holder, the node it brought in no longer
counts on any member, and it leaves the swarm (child 4: c4_rolepath,
c4_origin, c4_voided).

- **env** node · **after** none · **destroys** `true` — the test claims two
  nodes for a User it generates and bans one of them, and a ban cannot be
  lifted. It runs in a world of its own, over four fresh nodes.
- **roster** `ha-u`, `ha-a`, `ha-b`, `ha-c`. The driver makes one User from
  new words and claims `ha-u` for it with `user.bootstrap`, so `ha-u` holds
  the User's key. `ha-a` claims itself from the same words, which gives it
  the three contracts of a claim, ManageSwarmAction among them, and the User
  on `ha-u` introduces it (`lib/swarm.py` `introduce`). `ha-b` joins through
  `ha-u` as a plain member, the User answering on `ha-u` (`lib/swarm.py`
  `admit`).
- **driver** `script.py` — (1) `ha-a`'s node token calls `user.adopt` on
  `ha-a` for `ha-c` (`lib/swarm.py` `adopt`), and the driver records the
  Membership it answers and, polled for up to 60 s, the roster each of the
  four nodes lists with `user.swarm_status`; (3) `ha-b` calls
  `user.carry_join` on `ha-a` over the link, an app registered on `ha-a`
  calls `user.adopt` there, and `ha-b`'s node token sends `user.adopt` to
  `ha-a` over the link; the driver records the contracts the carry streamed,
  the Memberships of `ha-b` that `ha-a` issued in `ha-a`'s set, and each
  refusal; (4) the User on `ha-u` expels `ha-a` (`facts.holder_adopt`).
- **oracle** `verify.py` — (1) the Membership names `ha-a` as its issuer,
  `ha-c` as its subject and the member permit alone; `ha-u`'s set holds its
  proposal with `ha-a`'s signature and no signature of the User; each of the
  four rosters lists `ha-c`; (3) the carry ended with `ha-b`'s own Membership
  from the User, `ha-a` issued no Membership of `ha-b`, and neither `ha-u`
  nor `ha-b` holds one; the app's call read `not permitted` and the call
  over the link `origin not allowed: network`; (4) within 60 s neither
  `ha-u` nor `ha-b` lists `ha-a` or `ha-c`, and `ha-c` reads itself
  `unclaimed` in `user.info`.

## Why the holder is claimed from the User's words

No op gives a member a management contract after it joined (`user.grant`:
pending operator decision), so a claim is the one way a node holds
ManageSwarmAction. It also puts the User's key on `ha-a`, and the oracle
checks that the adoption did not use it: the call goes out with `ha-a`'s
node token, never as the User. For the same reason the depth-2 step (`ha-c`
granted ManageSwarmAction adopts a fourth node) is left to the unit tests
(`mod/user/src/swarmstate/chain_test.go`, `mod/user/src/chain_read_test.go`).

## Why `ha-c` leaves

`ha-c`'s Membership rests on `ha-a`'s Membership and ManageSwarmAction
contract. The User's ban of `ha-a` voids it (`swarmstate.VoidedBy`): each
member that adds the ban closes its links with `ha-a` and `ha-c` and pushes
the ban to each one it was linked with, and `ha-c` accepts it, since it voids
`ha-c` (`receiveExpulsion`), and leaves the swarm. An Expulsion is signed
with the User's key (a ManageSwarm holder's expel: pending operator
decision).

## What it does not judge

- A holder's manager calling `user.adopt`: `TestManagerAdoptsWithTheNodeKey`
  holds it.
- The expiry of the holder's contracts: `TestChildLeavesAtIssuerMembershipExpiry`
  and `TestChildLeavesAtIssuerManageSwarmExpiry` hold the wake and the events
  (`mod/user/src/chain_read_test.go`).
