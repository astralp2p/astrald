# relay-contract-forwarding

A new member learns another member's app from the member that carries its
join, with no link to the app's host, and then reaches the app through that
host.

- **after** `adopt-node` (node1 and node2 in the User's swarm) ·
  **destroys** `true` — node3 joins the swarm, and node2 dials no one.
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go):
  - node2 registers the greeter app, which serves `hello`, and `apphost.hosts`
    on node1 names node2 for it;
  - dialing is switched off on node2 and node3 (`/mod/tcp`, `/mod/kcp` and
    `/mod/tor` `settings/dial` in the tree), so no link between them can form;
  - node1 and node3 learn each other's endpoint, and node1 links to node3
    (`nodes.new_link`) because node3 cannot dial;
  - node3 joins through node1 over that link, and the User answers the join
    request on node1 (`tests/e2e/internal/swarm` `JoinAndAnswer`);
  - within 30 s, `apphost.hosts` on node3 names node2 for the greeter, while
    `nodes.links` on node3 holds no link to node2;
  - node3 may dial again, a visitor app registers on node3, and within 30 s
    `apphost.hosts` on node2 names node3 for the visitor;
  - the visitor calls `greeter:hello`; node3 routes the call through node2,
    and the greeter answers `hello, <visitor>`.
- **oracle** `verify.py` — every step held, and `apphost.hosts` on node3 still
  names node2 alone for the greeter.

node3 learns the greeter's host by sync from node1 alone: node2 and node3 cannot
dial, so no node2–node3 link carries the greeter's hosted identity contract.
node2 adds the contract to its swarm state, node1 follows node2's swarm state,
and node3 follows node1's (astrald `mod/user/src/swarm_members.go`
`onContractIndexed`, `mod/user/src/swarm_sync.go` `followPeer`). A node routes a
query for an app through the subjects of the app's hosted identity contracts it
holds (astral-docs `topics/app-routing.md`, Resolving the host), so node3 routes
the visitor's call through node2. The oracle judges that node3 holds the
contract and routes through node2, not which sync delivered it.

The visitor's call needs a node3–node2 link, so it runs after node3 may dial
again; by then node3 already holds the greeter's contract from node1. node2
admits the call that node3 relays for the visitor only once node2 holds the
visitor's hosted identity contract, which reaches it by the swarm state sync, so
the call waits for it.
