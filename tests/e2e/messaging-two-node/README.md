# messaging-two-node — mail, its receipt and its refusal cross a link

ann's mailbox is hosted on node1, and ben's and cal's on node2. ann writes to
ben, ben reads it, node2's receipt stamps ann's row on node1, and ben's answer
reaches ann. Then ann writes to cal, whom node2's authority lets receive from
nobody, and node2's refusal reaches ann with its own words. Last, ann asks ben
for a path nothing on node2 serves, and node2's missing route reaches ann as a
missing route.

- **env** node · **start** `two-nodes` · **saves** — · **host_listener** —
  each node's authority listens at the node's `authority_url`
- **driver** `script.py` — mint ann on node1, and ben and cal on node2, with
  `messaging.create_mailbox`; wait, within 30 s, until `apphost.hosts` on
  node1 names node2 for ben and for cal, and on node2 names node1 for ann; ann
  sends, ben waits and reads, and ben answers; ann sends to cal; ann queries
  `e2e.no_such_path` on ben.
- **oracle** `verify.py` — node1 names node2 as ben's and cal's host, node2
  names node1 as ann's host, each node's authority was asked its own participant's side, the rows on both nodes
  record the landing, the receipt and the answer, and ann's send to cal
  answered `delivery failed: the recipient does not take messages from you`
  and left those words on her failed row, and ann's query of the unknown path
  ended `RouteNotFound`.

## What this proves that the unit tests do not

The unit tests route a delivery to a module in the same process. Here the
delivery leaves node1 as a relay query that names ann as the caller and ben as
the target, node2 admits node1's relay for ann, and mod/messaging on node2
stores the message. The receipt makes the same trip the other way.

The refusal takes the same path. node2 accepts the delivery to cal and answers
`messaging.ErrNotAdmitted`, the link carries the answer to node1, and node1's
relay path passes that answer on instead of a missing route. A sender reads a
refusal across nodes as it reads one on its own node.

The unknown path takes the same path too, and it guards the other side of that
rule. node2 has no route for it and answers the generic reject code 1 over the
link, because a link response has no code of its own for a missing route.
node1's relay path counts code 1 as no route, so ann reads `route_not_found`
and not a refusal.

## Why each node knows where the other's participants are hosted

node1 routes to an identity it does not host through a hosted identity contract that
identity issued: mod/apphost's query preprocessor names the contract's subject
as a relay. `messaging.create_mailbox` on node2 signs and indexes one for each
participant, node2 adds it to its swarm state, and node1 follows that swarm
state (mod/user's `onContractIndexed` and `followPeer`). No step of the test
hands node1 either contract. The sync runs on its own goroutines, so the
driver waits until `apphost.hosts` on node1 names node2, and the oracle checks
those hosts first: without them neither send had a route.

The way back is the same sync the other way. `messaging.create_mailbox` on node1
indexes ann's hosted identity contract, node1 adds it to its swarm state, and node2
follows that swarm state. The driver waits until `apphost.hosts` on node2 names
node1 for ann, so node2 already knows where ann is hosted when the receipt and
the answer leave. A node pushes no contract with the query.

## Why each node serves its own authority

A message asks `mod.messaging.send_message_action` of its sender on the sending node
and `mod.messaging.receive_message_action` of its recipient on the receiving node. Each
node names its own authority, and each authority here admits only its own
participant's side. A question put on the wrong node is refused there, and the
oracle reads both records. node1's authority admits ann's send to cal, so the
refusal the oracle judges is node2's.
