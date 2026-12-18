# nearby-adopt-ports

An unowned node joins a User's node that listens off the default ports through
nearby alone: the User's node broadcasts Stealth, its status carries its listen
ports sealed under its identity, and nothing gives the joining node an
endpoint.

**UNVERIFIED LOCALLY.** This scenario runs only in the Linux VM lab, and its
join the User answers (`user.join`, `user.answer_request`) has not been run
there. The custom ports sit on `node1`, because the node that joins dials the
node it joins. Expect red until the operator runs the nearby suite.

- **roster** `node1`, `node2` · a VM world (`ops = ["noop"]`): nearby needs a
  LAN, and a local world has none. `node1` listens on `tcp 1800` and
  `kcp 1810` (`[config.node1.tcp]`, `[config.node1.kcp]`); `node2` listens
  on the defaults. Both ports move, so a dial to a default port reaches
  nothing.
- **driver** `script.py`: claims `node1` for a User with generated words.
  `node2` then calls `user.join` through `node1` and the User answers the
  request on `node1` (`lib.swarm.admit`). The driver lists `node2`'s links to
  `node1` right after the join.
- **oracle** `verify.py`: the membership the join returned is `node1`'s (it
  holds the manager role from `user.bootstrap`, so it issues the membership of
  a join for no power itself, `proposeJoin`) and names `node2`; right after it `node2` held at least one link it dialed to
  `node1`, and every such link ends at `node1`'s LAN address on `tcp 1800` or
  `kcp 1810`; `node2` holds the contract, and each node lists the other
  linked.

`node2` may also hold `node1`'s Visible status from before the claim, which
carries the same ports plain. Either way every link it dials reaches `node1`
at a carried port, because `node1` listens nowhere else.

The listing of an unowned node and its alias are `nearby-adopt`'s. The sealed
ports of two sibling nodes are `nearby-stealth-meet-ports`'s.

Ticket: [Carry listen ports in nearby statuses, sealed in Stealth mode](https://wiki.satforge.dev/doc/carry-listen-ports-in-nearby-statuses-sealed-in-stealth-mode-g6pAQZTYlY),
acceptance criterion 8.
