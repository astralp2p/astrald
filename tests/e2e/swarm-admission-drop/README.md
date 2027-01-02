# swarm-admission-drop

A swarm state admits an entry only when its anchor is the user or a member. An
entry anchored to neither is dropped and never passed on. An entry whose
issuer lost its power stays in every set and no node acts on it.

- **after** `swarm-answers-diverge` (node1, node2 and node3 in the User's swarm,
  node3 Privileged) · **restart** `node2` · **destroys** `true` — the scene
  holds an expulsion.
- **driver** `script.py` with the Go program `driver/` — plants the scene into
  node2's VFS `swarmstate` with `vfs.write`, as the holder of node2's
  token, and prints the IDs of the entries. No op adds them to the set: the
  node watches the files and rescans them about 1 s after a write, and a restart
  makes `Load` re-check every file at once.
- **runner** — restarts node2 between driver and oracle, so its set loads and
  re-checks every file.
- **oracle** `verify.py` with the same program — within 90 s the three nodes
  hold every kept entry and the contract of the powered approver, and none
  holds the foreign entry or a contract of the expelled approver. node2 lists
  every planted file in that VFS, the foreign one included. After 5 s the
  sets are read again.

## The scene

The entries are signed by four throwaway keys and by the User. The program signs
for the User with the User's token on node1, which holds its key. No node key
signs: a node refuses its own key to a caller that is the node
(`mod/crypto/src/sign_guard.go`), and the holder of a node token is no one
else.

| entry | signed by | anchor | result |
|-------|-----------|--------|--------|
| three Memberships: a filer, and two approvers that carry swarm_manager_role | the User and the key | the User | kept |
| a request for `mod.objects.read_object_action`, filed by the filer | the filer | a member | kept |
| an expulsion of the first approver | the User | the User | kept |
| a Decline of the request | the User | the User | kept (the control that spreads) |
| each approver's Approval, proposal and issuer signature, and the filer's signature on its link | the approver, the filer | a member | kept |
| a Decline of the request by a fourth key | that key | none | dropped |

With `contract_auto_approve` off, as here, no node answers a contract request on
its own, and the set holds only what the scene plants. The read is a grantable action,
so the approvers' links pass it one hop and every set admits them.

## What each half shows

- **Dropped.** node2 reads the foreign Decline at its start and refuses it, so
  its set never holds it and its follow never lists it: the reader does not
  admit it. Its file stays, since nothing removes a file. node1 and
  node3 follow node2, hold the kept Decline of the User, which proves the
  entries reach them, and never receive the foreign one.
- **Stays, not acted on.** Both approvers' batches enter every set, the
  expelled one's too. Every node builds the contract of the approver the User
  did not expel and none builds one for the expelled approver, whose signatures
  are in the set: an entry's power is decided when a node reads it, not when it
  admits it.

The in-process twin of the second half is
`TestDepoweredEntryStaysInSetAndIsNotActedOn`, and of the plant
`tests/e2e/internal/swarmplant` `TestPlantedSceneIsAdmittedOrDroppedWhenTheNodeStarts`.
