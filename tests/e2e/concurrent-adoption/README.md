# concurrent-adoption

A fresh node joins the swarms of several Users at once, and exactly one
membership wins. Every other join is refused cleanly, the node holds the
winner's contract alone, and its swarm lists no node of a losing User. The
race runs five times, on five fresh nodes.

- **root** (no `after`) · **destroys** `true`: every node of the roster ends
  claimed. Roster: `cadu1`-`cadu4` (the adopters), `cadp1`-`cadp5` (the
  prizes); the `cad` prefix is this test's own.
- **driver** `script.py` — each `cadu` node is claimed by a User of its own
  (token-less `user.bootstrap`). For each prize in turn, the prize learns every
  adopter's endpoint and calls `user.join` through each of the four at once; each
  adopter files a join request of the prize and proposes its membership, and
  the prize signs all four proposals. Once every adopter holds the prize's
  signature, the four adopters answer at the same moment with
  `user.answer_request`, each on its own node and as the node: an adopter
  holds the manager role from `user.bootstrap`, so it issues the membership
  of a join for no power itself (`proposeJoin`,
  `mod/user/src/join_filing.go`). Each outcome and its start and
  end time (ms from the first answer) is the fact `rounds`; the Users are the
  fact `adopters`.
- **oracle** `verify.py` — per round:
  1. exactly one join was answered with a membership; each other was refused
     `the node has an active contract`;
  2. the prize's `user.info` is `claimed` under the winner's node, its
     `contract_id` is the membership the winner's join answered, the contract
     the prize serves to the winner's node is the same object, and the
     prize's log announces one activation;
  3. within 30 s the prize lists the winner's node and itself in
     `user.swarm_status` and the winner lists the prize; at no poll, and for
     5 s after, does the prize list a node of a losing User in
     `user.swarm_status` or `user.list_siblings`.

  A failing round adds the prize's log lines about the contracts it took
  (`[user] hello, …`, one per contract it set active) to the verdict.

## What it guards

`claim()` (mod/user/src/contracts.go) checks that the node has no active
contract and sets one under `mod.mu`. Without the lock around the check and
the set, every membership that arrives inside that window passes the check and
the node keeps whichever it set last. The oracle then sees more than one
winner, a `user.info` that disagrees with some winner, and a prize that lists
a losing User's node.

Each User answers, so every loser's carrier ends up with a membership of the
prize that the prize refused (the leftover `claim-race` names under "Not
checked"), and its roster may list the prize. The oracle therefore judges the
prize, which must keep one User, and not the losers' rosters.

## Place in the plan

A root test that destroys: it forks a world of its own with nine fresh nodes,
so no other test's roster is touched. It is in `main.suite` and
`integration.suite`, and needs nothing but the session view and
`lib/nodefs.py` (for the log lines), so it runs in a local or a Docker world.
