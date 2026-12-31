# vfs-access-by-role — which VFS an app, the User and a node may read and write

A VFS belongs to one identity. Its owner reads and writes it (`vfs.OwnerRole`),
the User and the node read and write any VFS, and the node's manager and a
swarm trusted member read any VFS and write none. An app is the owner of its own
VFS only. It reads no file of node1's VFS `swarmstate`, and reads the entries that
concern it with `user.read_swarm_state_entry`.

- **env** node · **start** `adopt-node` · **saves** — (an observer: node1 and
  node2 end as adopt-node left them; the changes are three apps, the files they
  write, and the requests two of them raise)
- **driver** `script.py` — register `app1` and `app2` on node1 and `app3` on
  node2. The User lists app1's VFS, which does not exist yet; each owner then
  writes a file into its own VFS, and that first use creates it. `app1` raises
  an app request about itself, `app2` one about itself and `app1` one about
  `app2`; the User answers the first two. Then 96 calls (`lib/vfsops.py`),
  each recorded under `<asker>.<op>.<target>`: the two apps read and stat the
  files of eight entries in node1's VFS `swarmstate`, read the eight with
  `user.read_swarm_state_entry` (`lib/swarmstate.py`), and list, read, stat and write their
  own VFS, the other's and node1's; the User and node1's token read and write
  app1's VFS and the User reads every entry; node1, over the link, reads and
  writes app3's VFS and node2, over the link, app1's; the User on node2, by a
  token node2 mints, reads app3's VFS.
- **oracle** `verify.py` — the User's first look reads `no such vfs`. Every call
  reads as the contract below. A read that is refused rejects the query and
  every other refusal is `not permitted`; a refused write may also read `reset`,
  and is judged by the state. An allowed read of an entry file hashes to the ID of
  its path, the op answers an app the entry the User holds, and an allowed read of
  a file is what its owner wrote. As the User the oracle reads each VFS: the
  owners' files and the allowed writes are there, and none of the refused writes
  left a file in app2's VFS, node1's, app3's or app1's. Three probes of its own:
  node2 is refused app1's file, node1 reads app3's file and cannot write app3's
  VFS, and the User reads app2's file.

## The contract

| asker | reads | writes |
|-------|-------|--------|
| an app, its own VFS | all of it | all of it |
| an app, another app's VFS or node1's `default` | nothing | nothing |
| an app, node1's `swarmstate` | no file | nothing |
| an app, with `user.read_swarm_state_entry` | the entries that concern it, below | — |
| the User, node1's token | every VFS of node1, every entry | the VFS of an app |
| node1, the swarm's manager, over the link | every VFS of node2 | nothing |
| node2, a Member, over the link | no VFS of node1 | nothing |

The entries that concern an app are the app requests it filed or that name it,
the approval of such a request, and the contracts it is party to
(`seesAppEntry`, `mod/apphost/src/authorizers.go`): `app1` reads its hosting
contract, its request, the User's answer to it and the request about `app2`;
`app2` reads the mirror of the first three and the same request about itself. The
registration request of an app is filed by its host before the app exists, so it
concerns no app and an app does not read it. Neither app reads the other's three,
or node2's membership contract.

## Why the User and the node write, and the manager does not

`mod/vfs/src/authorizers.go` answers `WriteAction` for the owner (`ownsWrite`)
and for the node (`isNode`), and `mod/user/src/authorizers.go` for the User
(`isUser`). No role answers it for a trusted member, a manager included, though
it answers a read (`SwarmTrustedMemberRole` for `ReadAction`). That is why node1,
the manager, reads app3's VFS over the link and its write is refused.

## Why a refused write is judged by state

`vfs.write` is sent its body at once. A node that refuses answers `not permitted`
and closes before it reads the body, and the body already sent can make the
stream end under the caller, so the refusal reads `reset` and not `not permitted`
(the same race `swarm-authz-matrix` records). A write that must fail gets a path
of its own, and the oracle lists each VFS afterwards for it.
