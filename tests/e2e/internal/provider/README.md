# tests/e2e/internal/provider

The shared Go helper of the object-provider drivers:
`objects-provider-registration-authz` and `objects-provider-read-robustness`,
and of the drivers that give an app clauses with `RequestClauses`, the discovery
drivers among them: an app that follows or discovers a service across the
swarm asks its host for `DiscoveryClause(service)`, and the User on node1
(`Session.User`) answers.
It is not a test: it has no `test.toml`, so the planner never loads it.

| file | holds |
|------|-------|
| `session.go` | `Load` of the session view, `Node` (with its `HostIP`), `UserToken`, `User` (a client of node1 with the User's token), `Connect` |
| `app.go` | `Register` of an app on a `Node`, which asks its host for clauses when it names any, `DiscoveryClause` (a `DiscoverService` clause for services on any node) and `DiscoveryClauseOn` (on the nodes named), the roles `Finder`, `Describer` and `Searcher`, `RegisterAs`/`RegisterRole` by role |
| `discovery.go` | `DiscoverOnce`: one discovery through a client, read to its end into a `Discovery` (providers, updates, services not granted, initial outcome, error), with `Complete`, `Hidden` and `Finds` |
| `request_clauses.go` | `RequestContract`: an app asks its host with `apphost.request_contract`, a client that holds the User's power answers the request, and it returns the contract the host answers; `RequestClauses` drops the contract |
| `provider.go` | `Provider`: an app that serves the objects ops with counting handlers, and `Serve` through `apps.ServeWith` with the app's own client, on a handler bound at the node's `host_ip` |
| `ops.go` | the `objects.find`, `objects.describe`, `objects.search` and `objects.read` handlers |
| `calls.go` | `FindAll`, `DescribeAll`, `SearchAll`, `ReadAll` as a caller, and `Emit` of the facts line |

A `Provider` counts every query of each op by key: the object id for find,
describe and read, the query text for search. Each op has a mode:

- `Answer` replies with the configured answer: no identity for find, the
  descriptors set for the id for describe, the results set for search, the
  bytes set for the id for read, or a reject for an id without bytes.
- `Claim` is find naming every identity of the claim list, repeats included.
- `Hang` accepts the query and holds it open, unanswered, until the caller
  closes it, the provider stops, or 2 minutes pass. `Holds` lists how long
  each hold lasted before its caller closed it.

A `Provider` binds its handler at `tcp:<host_ip>:0` and registers the bound
address, its port resolved (astral-go `Handler.Endpoint`). The node dials that
endpoint for every query, so it reaches the test host from a Docker container
as from a local process. `Serve` fails for a node without a `host_ip`, and a
test that serves a `Provider` declares `host_listener`.

A hosted app registers as a finder, describer or searcher by its hosted
identity role (`mod/apphost` authorizers); it asks its host for no contract.

Several providers serve in one process. Each has its own client and its own
`routing.App`, and none uses the process-default client, so a driver calls
`RegisterFinder`, `RegisterDescriber` or `RegisterSearcher` itself, from a
registration hook or directly.

A driver imports it as
`github.com/astralp2p/astrald/tests/e2e/internal/provider`.
