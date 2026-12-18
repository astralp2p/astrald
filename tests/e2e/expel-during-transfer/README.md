# expel-during-transfer

The User bans node2 while an app of node2 is reading a large object from
node1, and the app cannot read again.

- **after** `adopt-node` (node1 and node2 in the User's swarm) ·
  **destroys** `true` — a ban cannot be lifted.
- **driver** `script.py` — the User stores a 32 MiB object on node1; node2
  registers the reader, an app that holds ReadObject through the chain
  node1 → node2 → app, which the User approves on node1 (`lib/clauses.py`
  `object_reader`); the reader opens a streaming read of the object from node1
  and takes the first megabyte at about 5 MB/s; the User expels node2 with the
  stream open; the reader keeps reading until the stream ends, breaks or
  stalls. That outcome is the `transfer` fact.
- **oracle** `verify.py`, by its own reads —
  - the ban was issued mid-read: some, and not all, of the object had
    arrived before `user.expel`;
  - node1: `user.list_expelled` holds node2 issued by the User; the roster
    drops node2; the object is still in `local`; control: the User reads its
    first bytes;
  - node2: settles as `unclaimed` within 30 s, so the ban reached it;
  - a new read of the object by the reader from node1 is a `QueryRejected`,
    never an answer and not a local denial: node1 refuses node2's links once
    node2 answered its ban (astral-docs `protocols/user/README.md`, Link
    admission), so the read ends unavailable (code 7).

## Why an app reads

node2 is a Member, and a Member reads no object of a sibling as itself:
`mod.objects.read_object_action` goes to a trusted member or a manager
(`mod/user` authorizers). An app of node2 reads one through
the chain node1 → node2 → app, as in `app-chain-reach`, and its query rides
the link from node2 to node1 that the ban closes.

## Open question: may a stream authorized before the ban finish?

Not asserted. astral-docs (`topics/user-and-swarm.md`, `user.expel`) say the
ban is "for good" and that the node's contract is cleared, and say nothing
about a stream the member opened earlier. In astrald, a query is authorized
once, when it arrives (`mod/objects/src/op_read.go` asks ReadObject, which the
reader holds through its chain), and nothing re-checks a running stream. The
ban closes the links between node1 and node2 from both sides: node1's when it
adds the expulsion (`mod/user/src/swarm_store.go` `onExpulsionAdded`,
`expel.go` `applyExpulsion`), and node2's when the ban reaches it
(`leaveSwarm`). The stream rides those links. The `transfer` fact and the
oracle's `note:` line in `verify.log` report what this run did: `ended`,
`received`, `complete` and `after_ban_s`.

Observed on this host: the stream ends in a plain EOF after 5 to 11 MB of the
32 MiB (cut within about 2 s of the ban, without an error: a client that does
not know the size cannot tell it from a finished read).
