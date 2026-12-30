# swarmstate-vfs-read-gate — who reads node1's SwarmState files through the VFS

node1 keeps its SwarmState as files of its VFS `swarmstate`, `/<kind>/<entry
ID>`, and is the evaluator of its VFSes. A caller the VFS's own rules refuse is
asked of the user module, which allows a read of the root or a kind folder
to a holder of SeeSwarm for the whole swarm, and a read of an entry path to a
holder of SeeSwarm for that entry, only when the file holds the ID its path
names. A Member reads all of it; a linked stranger and a hosted app read none; a
path whose file holds another ID is refused to everyone the gate decides for.

- **env** node · **start** `adopt-node` · **saves** — (an observer: node1 and
  node2 end as adopt-node left them; the changes are one more node,
  `gatestranger`, claimed and linked, and one app on node1)
- **driver** `script.py` — claim `gatestranger` for a second User with a
  token-less `user.bootstrap` and link it to node1 from its own side. As the User
  read node2's membership contract from node1's VFS `swarmstate`, and as node1's
  token write its bytes into the same kind folder under the name of an ID the
  bytes do not have. Then five askers make the same seven reads of node1's VFSes
  (`lib/vfsops.py`): the User and node1's token locally, node2 and the stranger
  over their links, and an app node1 hosts, locally. The seven are a listing of
  the root, of the kind folder and of the root of the VFS `default`, and a read
  and a stat of the entry's file and of the misnamed file. The driver removes the misnamed
  file when the askers are done.
- **oracle** `verify.py` — each asker's allowed set is exactly the contract
  below, and every other read is a plain refusal (`vfs.read` rejects the query,
  every other op answers `not permitted`). What the allowed reads answered is
  the entry: its bytes hash to the ID of the path. The fixture holds: the User
  and node1 read the misnamed file, its bytes have the real entry's ID, and the
  Member's listing of the kind folder names it. Node1's own state: the misnamed
  file is gone and the entry still hashes to its ID. Probes of its own: the
  Member reads the entry again, the stranger is refused it and its listing of
  the root, and the stranger is claimed by another User and not in the
  roster.

## The contract

| asker | node1 answers |
|-------|---------------|
| the User, node1's token | every read, the misnamed file and the VFS `default` included |
| node2, a Member | a listing of the root and of the kind folder; a read and a stat of the entry |
| the linked stranger | nothing |
| a hosted app | nothing: the entry read here is node2's membership, which concerns no app |

The member's refusals are the gate's own rules: the VFS `default` holds no
SwarmState, so SeeSwarm is never asked (`OpAuthorize` in
`mod/vfs/src/op_authorize.go` refuses every other name), and the misnamed file is refused by the ID match
(`fileID.IsEqual(id)`). The misnamed file is the proof of the second: it holds
the bytes of an entry the Member reads under their own name, the same kind
folder, and only the name differs.

## Why the stat beside each read

`vfs.read` answers raw bytes, so a refusal is a rejected query with no reason,
and a path that does not exist rejects as well. `vfs.stat` of the same path
answers `not permitted` before it looks the path up, so a refused stat says the
gate refused and not that the file was absent. The User's read of the misnamed
file, and the Member's listing, say the file was there.

## Why the misnamed file is written and removed

No op adds a file to the VFS `swarmstate` but `vfs.write`, which node1's token holds
(`mod/vfs/src/authorizers.go`, `isNode`). A node skips a file that its entry's
kind and ID do not name when it indexes the folder
(`mod/user/src/swarmstate/load.go`, `readFile`), so the file does not enter the
swarm; the driver still removes it so the world is as the next test expects it.
