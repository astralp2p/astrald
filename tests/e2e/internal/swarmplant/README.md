# tests/e2e/internal/swarmplant

The shared Go helper of the SwarmState drivers `swarm-answers-diverge`,
`swarm-admission-drop` and `app-request-expired`. It is not a test: it has no `test.toml`, so the planner
never loads it. The session view comes from `tests/e2e/internal/provider`.

| file | holds |
|------|-------|
| `node.go` | `Node`, a node reached with a token, from `AsNode` (its node token) or `AsUser` (the user's token), and its `Signer` |
| `entries.go` | `Signer`, `Throwaway` keys, and builders of the signed entries: `Request`, `Decline`, `Approve` and its `Batch`, `Countersign`, `Membership`, `Expulsion` |
| `plan.go` | `Scene`, the entries of `swarm-admission-drop`, `Plant` of a scene into a node, and `Planted.Problems`, which names what a set lacks or holds beyond the expectation |
| `apprequests.go` | `HostedApp`, the hosting contract of a throwaway host to a throwaway app, `AppRequest`, an app's request filed at any time, and `ExpiryScene`, the entries of `app-request-expired` |
| `files.go` | `Plant` of one entry into a node's `/swarmstate` folder through `vfs.write`, and `Files` that lists the folder |
| `read.go` | the entries a node's set holds: `Set`, `Held`, `Each` |
| `plant_test.go` | the in-process twin of the plant: one node, planted, restarted, and read back |

## What a plant is

No op adds an arbitrary entry to a set. A node indexes files written outside
Add at its next rescan (`swarmsync.Poll`, every `PollInterval`, 30 s with
jitter) and at its start. A scenario writes an entry into the `/swarmstate`
folder of a node with `vfs.write`, as the holder of the node's token, and
restarts the node, so `Load` re-checks the files at once and admits each entry
or drops it by its anchor.

## What signs

A node refuses a signature under its own key to the caller that is the node
(`mod/crypto/src/sign_guard.go`), so the holder of a node token signs no entry
as the node. The helper signs as the user, through the user's token on the
node that holds its key, and as throwaway keys it holds itself.
