# tests/e2e/internal/appchain

The shared Go helper of the app-chain drivers: `app-chain-reach` and
`app-chain-moved`. It is not a test: it has no `test.toml`, so the planner never
loads it.

| file | holds |
|------|-------|
| `app.go` | `App`, `Register` on a node, `Request` and `CheckRequest` for ReadObject (`objects.ReadObjectAction`), `StoreBait`, `Read` from another node, `AwaitRefusal` and `AwaitRead` with their `Check` forms |
| `discovery.go` | `Advertise` a provider on a node, `Discover` as an app (a `provider.Discovery`, which holds `Hidden` and `Finds`), `AwaitDiscovery`, and the `Check` forms of the discovery steps: `CheckDiscoveryHidden` for an app, which no contract can grant discovery, and `CheckUserFinds` for the User |
| `set.go` | `ReadSet` of a node's swarm state, `Chain`, and `Set.Problems`, the check of a request's contracts |
| `judge.go` | `NewChain` from the strings of a fact, and `Judge`, the wait for every node's set to hold a chain |

An `App` is registered through the node's own token with no VFS, and calls with
a client of its own token. `Request` calls `apphost.request_contract` for
ReadObject at delegation 0, has a client of the User approve the request on a
Privileged node as that node (`provider.RequestContract`), and returns the contract from the
host to the app.

`Refused` is a rejection with the default code, how a node answers a caller
its authorizers refuse. `AwaitRefusal` retries every other failure for 60 s,
since a route that the swarm state sync has not made yet is no refusal.
`AwaitRead` retries every failure and checks the bytes against the object ID.

`Set.Problems(Chain)` lists what a node's set lacks of a request's chain or
holds beyond it: the request, the Approval, one host link from the approver and
one app link from the host, both naming the request and signed by both parties.
The host link passes ReadObject at delegation 1, the app link at delegation 0,
and the app link expires no later than the host link. No contract names the app
but one of its host.

`go test ./tests/e2e/internal/appchain` tests the refusal classes and
`Set.Problems`.

A driver imports it as
`github.com/astralp2p/astrald/tests/e2e/internal/appchain`.
