# swarmstate-vfs-read-gate — who reads node1's SwarmState, by file and by op

node1 keeps its SwarmState as files of its VFS `swarmstate`, `/<kind>/<entry
ID>`. The rules of `mod.vfs.read_action` alone decide who reads the files: the
User, node1 and a trusted member do, and an ordinary Member, a linked stranger and
a hosted app without a contract do not. A Member reads an entry with
`user.read_swarm_state_entry`, which asks SeeSwarm for that entry.

- **env** node · **start** `adopt-node` · **saves** — (an observer: node1 and
  node2 end as adopt-node left them; the changes are one more node,
  `gatestranger`, claimed and linked, and one app on node1)
- **driver** `script.py` — claim `gatestranger` for a second User with a
  token-less `user.bootstrap` and link it to node1 from its own side. As the User
  find node2's membership contract in node1's SwarmState. Then five askers make
  the same six reads of node1 (`lib/vfsops.py`, `lib/swarmstate.py`): the User and
  node1's token locally, node2 and the stranger over their links, and an app node1
  hosts, locally. The six are a listing of the root, of the kind folder and of the
  root of the VFS `default`, a read and a stat of the entry's file, and
  `user.read_swarm_state_entry` of the entry.
- **oracle** `verify.py` — each asker's allowed set is exactly the contract
  below, and every other read is a plain refusal (`vfs.read` rejects the query,
  every other op answers `not permitted`). What the allowed reads answered is the
  entry: the file's bytes hash to the ID of the path, and the op's answer is the
  entry the User loaded. Probes of its own: the User reads the entry again, the
  Member is refused the file and reads the entry with the op, the stranger is
  refused both, and the stranger is claimed by another User and not in the roster.

## The contract

| asker | node1 answers |
|-------|---------------|
| the User, node1's token | every read |
| node2, a Member that is no trusted member | `user.read_swarm_state_entry`, and no VFS read |
| the linked stranger | nothing |
| a hosted app | nothing: it holds no contract for the VFS, and the entry read here is node2's membership, which concerns no app |

## Why the stat beside the read

`vfs.read` answers raw bytes, so a refusal is a rejected query with no reason,
and a path that does not exist rejects as well. `vfs.stat` of the same path
answers `not permitted` before it looks the path up, so a refused stat says the
rule refused and not that the file was absent. The User's reads say the file was
there.
