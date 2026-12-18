# app-finder-read

A notes app on node2 holds a note that no repository holds. The app serves
`objects.find` and `objects.read` for the note and registers as a finder. A
read on node2, and node1's read for node2, both come back with the note's
bytes, served by the app.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go) in
  `drive` mode:
  1. the notes app, registered on node2, asks for no contract. It serves
     `objects.find` and `objects.read` through `apps.ServeWith` with its own
     client, and registers as a finder from a registration hook: node2 backs
     `mod.objects.register_finder_action` with the hosted identity role;
  2. `objects.find` on node2 names the notes app alone;
  3. `objects.read` on node2, with no repository, returns the note's bytes;
  4. node1's own `objects.read`, targeted at node2, returns the same bytes;
  5. the notes app served both reads, each to node2 as caller.
- **oracle** `verify.py` — every step held, plus the same flow with a fresh
  app and note (`driver verify`).

A read with no repository reads from the candidates the finders name. A
candidate other than the node receives an `objects.read` from the node, as the
node, with `zone=dv` (`mod/objects/src/op_read.go`). An app finder that names
itself therefore makes the app the source of the bytes.

An app registers as a finder only on the node that hosts it, and only that
node's finders see it. node1's own swarm finder asks node2's `main` repository
alone (`mod/user/src/object_finder.go`), so node1's read reaches the notes
app by targeting node2. node2 answers a query from the network from its own
finders, the notes app among them.

node1 reads with its own token. No node relays a query as the User, so node1
refuses to route the User's query to node2. node1 holds the manager role, so
node2 lets it read (`mod.objects.read_object_action` by
`mod.user.swarm_trusted_member_role`, `mod/user` authorizers).

The app asks for a two-minute finder lease. The lease outlasts the flow and
lapses soon after it, so no later test in the world meets the app in node2's
fan-out.
