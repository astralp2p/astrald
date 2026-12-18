# nearby-stealth-meet-ports

A fresh node joins a Stealth node of one User, both listening off the default
ports and holding no endpoint of each other, and within two status periods
the two link and hold each other's Stealth status: each Stealth status carries
its node's listen ports sealed under the node identity, and the sibling that
recognises the node opens them.

**UNVERIFIED LOCALLY.** This scenario runs only in the Linux VM lab, and it
was migrated from two claims with one User's words and the nearby contact to
the join the User answers without running it. Expect red until the operator
runs the nearby suite.

- **roster** `node1`, `node2` · a VM world (`ops = ["noop"]`): nearby needs a
  LAN, and a local world has none. `node1` listens on `tcp 1800` and
  `kcp 1810`, `node2` on `tcp 1801` and `kcp 1811` (`[config.<node>.tcp]`,
  `[config.<node>.kcp]`), so a dial to a default port reaches nothing.
- **driver** `script.py`: claims `node1` with `user.bootstrap` and generated
  words; `node2` calls `user.join` through `node1` while the User answers on
  `node1` (`lib.swarm.admit`); both then broadcast Stealth. It records both
  nodes' links to each other just before `node2`'s join, then polls both
  nodes every 2 s, for up to 240 s from `node2`'s join, until they share a
  link and each holds a Stealth status of the other. It records each node's
  nearby entry of the other, the stored modes, the endpoints each resolves
  for the other, and the links with their endpoints.
- **oracle** `verify.py`: the join returned `node1`'s membership naming
  `node2` (`node1` holds the manager role from `user.bootstrap`, so it issues
  the membership of a join for no power itself, `proposeJoin`); neither node held a link to the other before `node2`'s join (the
  join dials `node1`, so they link before it returns); they share a link and
  hold each other's Stealth status within 200 s of the join (two status
  intervals of at most 95 s, and 10 s for the dial and the polls); every link
  a node dialed went to the other's LAN address on its carried `tcp` or `kcp`
  port; each entry carries a stealth hint and one `mod.nearby.sealed_ports`,
  no public profile and no `mod.nearby.listen_ports`; no node stores a mode
  other than Stealth; each node resolves the other at its carried ports and
  at neither `1791` nor `1792`.

Nothing gives either node an endpoint or an alias, and the driver does not
scan: `node2`'s join finds `node1` through nearby. Before the join `node2` may
cache `node1` as an unowned Visible node from before `node1`'s claim, and
`node1` caches the unowned `node2`; the Stealth status each sends as the
User's node replaces that entry, so the entries, endpoints and links the
oracle reads come from the sealed ports. `nearby-adopt-ports` covers the join
to a node off the default ports from a node on them.

Ticket: [Carry listen ports in nearby statuses, sealed in Stealth mode](https://wiki.satforge.dev/doc/carry-listen-ports-in-nearby-statuses-sealed-in-stealth-mode-g6pAQZTYlY),
acceptance criterion 7.
