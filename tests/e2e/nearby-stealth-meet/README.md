# nearby-stealth-meet

A fresh node joins the User's swarm through `node1` and meets `node1` and
`node2` on the LAN in stealth, with nothing set up by hand: no scan, no
endpoint, no alias. Its new user reaches both members' user modules through
nearby, where a member that does not hold a link with it has its link task
woken, and every status the nodes hold of each other is a stealth status.

**UNVERIFIED LOCALLY.** This scenario runs only in the Linux VM lab, and it
was migrated from a claim with the User's words and the nearby contact to the
join the User answers without running it. Expect red until the operator runs
the nearby suite.

- **start** `nearby-adopt`: `node1` and `node2` are the User's, both
  broadcasting stealth; the reflector is unowned.
- **roster** `node1`, `node2`, `reflector`.
- **driver** `script.py`: the reflector calls `user.join` through `node1`
  while the User answers on `node1` (`lib.swarm.admit`). While every node's
  log is recorded, it waits until `node1` and the reflector list each other
  linked and `node2` and the reflector list each other, and then until the
  reflector lists `node1` as verified from a status other than the one it
  held at the join (`node1`'s next periodic status, at most 95 s after the
  join), at most 240 s in all. It records the swarm views at the meet and the
  time of the meet and of the recognition.
- **oracle** `verify.py`: the join returned `node1`'s membership of the
  reflector (`node1` holds the manager role from `user.bootstrap`, so it
  issues the membership of a join for no power itself, `proposeJoin`); before it neither `node1` nor `node2` listed the reflector; the
  three met; `node1` and `node2` each logged a nearby step for the
  reflector: `nearby peer … is a linked sibling`, `nearby peer … is not a
  swarm member`, or the wake `sibling … is nearby at …, linking now`; the
  entries the nodes hold of each other carry a stealth hint and no public
  profile.

The join finds `node1` through nearby: by the stealth hint `user.join`
recognises under `node1`'s identity, or by a Visible status of `node1` the
reflector still holds from before `node1`'s claim. `nearby-join` proves the
stealth route alone.

`node1` and `node2` hold the reflector, unowned, as a verified visible node
under the same IP when it joins. nearby emits `PeerSeen` when the user of a
cached node changes, so the join alone reaches their user module, and the
oracle requires that each acted on it. It does not require the wake: `node2`
follows `node1`'s SwarmState and links a member it lists, so whether `node2`
lists the reflector, or holds a link with it, when the reflector's first
stealth status arrives is a race (`mod/user/src/peer_seen.go`). The reflector
cannot recognise `node1` that fast: `node1`'s last status reached it while it
was unowned, so it holds that status unrecognised until `node1`'s next
periodic status (astral-docs `protocols/nearby/README.md`, status processing
step 4).

The reflector may also hold `node1`'s Visible, adoptable status from before
`nearby-adopt` claimed `node1` seconds earlier. That entry is verified, lives
5 min, and makes the unowned reflector drop `node1`'s later Stealth status
(status processing step 7). So the driver waits for a status whose nonce
differs from the entry the reflector held at the join, and the oracle fails
when none came.
