# link-session-migrate

`nodes.migrate_session(start=true)`, started on the reading node, moves a
live 32 MiB read onto a second link with no byte lost, duplicated or
reordered; both nodes then report the session on the new link, and closing
the old link leaves the read whole.

- **after** `adopt-node` (node1 and node2 adopted siblings, one link) ·
  **destroys** `true` — the world ends with the adopt-node link closed, a
  second link in its place and a 32 MiB object on node2.
- **driver** `script.py` — node2, with its own token, stores a 32 MiB
  object, generated from a seed (`lib/blobgen.py`); node1, with its own
  token, opens `objects.read` of the object on node2 on the one link node1
  holds (Ls), with a paced reader held before its first read (64 KiB reads,
  8 ms apart, 15 s stall timeout, a sha256 at every MiB); as the User on
  node1 it opens a second link Lt to node2 at node2's `lan_endpoint`; then
  releases the reader. At 8 MiB it takes the stream's session from node1's
  and node2's `nodes.sessions` (link Ls) and calls
  `nodes.migrate_session(session, Lt, start=true)` as the User on node1.
  Right after the ack it records both nodes' session rows, node1's link byte
  counters, and the answer of a second migrate to Lt. After 2 MiB more it
  closes Ls on node1, then reads to EOF. Judges nothing.
- **oracle** `verify.py` — regenerates the 32 MiB from the seed, checks it
  against the hash and size in `object_id`, and compares the driver's length,
  final digest and per-MiB running digests with its own; a mismatch names
  the first differing MiB. The read did not stall (longest gap under 10 s)
  and reached EOF. The migrate started between 4 MiB and 8 MiB before the
  end and answered an ack. Before it both nodes listed the session on Ls,
  right after it both list it on Lt. The second migrate answered
  `session already on link`. Ls carried at most 256 KiB between the ack and
  its close; Lt carried at least 2 MiB more than before the migrate. Its own
  reads: Lt held by both nodes with `outbound` flipped, Ls by neither, and
  within 10 s no session of the read listed on either node.

why a seed: the oracle judges the stream against bytes it made itself, and
the hash in `object_id` proves those are the bytes node2 stored. The
driver's per-MiB digests are the one input the oracle does not own.

why the read before Lt: a new query rides the newest healthy link (astrald
`mod/nodes/src/link_pool.go` `SelectLinkWith`), so a read opened after Lt
would ride Lt itself.

Changed assertion: the driver used to store the object on node2 and read it
back as the User on node1, which node2 admitted as a swarm node relaying for the
User. Relaying as the User ends for every member, and a query that rides that path
is then rejected before any op answers. node2 stores the object with its own
token and node1 reads it with its own, as a swarm member asking for itself; the
oracle's judgements are unchanged.

why both nodes' rows right after the ack: a session that is migrating is not
listed (astrald `mod/nodes/src/op_sessions.go`), and by verify time the read
is over.

On master `9f647ff1` the read lost data in 11 of 20 runs: the responder
resumes writing on Lt as soon as it reads `resume`, while the initiator
moved the session onto Lt's mux only after `done`
(`mod/nodes/src/migrate_session.go` `initiateMigration`). node1's Lt mux
answered the first data frames with a Reset, the frames were dropped, and
node2 closed the session. The initiator now attaches the session to Lt
before it sends `resume`.
