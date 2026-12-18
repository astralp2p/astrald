# messaging

messaging hosts mailboxes and carries mail between them. A participant is an
identity with an inbox and an outbox. This node hosts a participant's mailbox
under a hosting contract the participant signs. The protocol is
[messaging](../../../.ai/system/protocols/messaging/README.md).

mod/mcp is one client of this module: its agents are participants, and its mail
tools call the `messaging.Module` methods under the bearer's identity.

## Participants

* `messaging.create_mailbox` mints a participant through apphost `MintApp`: a
  key this node stores and indexes and this node's hosted_app contract to it.
  It adds a hosting contract, an optional alias, an apphost access token, and a
  row in the hosting index.
* The index row is written last. A create that fails at an earlier step leaves
  no served mailbox.
* The hosted_app contract is pushed to no sibling. `mod/user` adds it to the
  swarm state, and a sibling learns it by sync.
* `mcp.create_agent` mints its agent through `CreateMailbox`.
* `messaging.delete_mailbox` revokes every apphost token of the identity,
  unsets its alias, and withdraws its mailbox.
* A withdrawal deletes the index row and every message the identity owns in one
  transaction. A correspondent's copy of a message stays.
* A delivery or a send admitted before a withdrawal writes its row before the
  withdrawal, or writes nothing.
* A withdrawal is local and is not a revocation. The hosted_app contract and
  the hosting contract stay valid until they expire, wherever they are held.
* The hosting contract names this node as its issuer and hosts nothing on
  another node. `mod/auth` holds no revocation path for a signed contract.

## Hosting

* A hosting contract has this node `N` as issuer and the participant `U` as
  subject. The mailbox's host is its issuer. The contract carries one clause for
  `mod.messaging.hosted_mailbox_role`, with delegation `0` and no constraints.
  The contract expires after `ContractDuration`, ten 365-day years. The length
  is not configurable.
* The hosting contract is separate from the hosted_app contract, so an
  identity can get a mailbox after its mint.
* The node holds `mod.messaging.hosted_mailbox_role` without a contract, so the
  chain walk ends at it. `hosts` looks the contract up: an active contract with
  issuer `N`, subject `U` and the clause.
* `messaging__mailboxes` is the hosting index: `identity`, `contract_id`,
  `expires_at` and `created_at`. Every column is required.
* The index is mirrored into memory at load.
* This node hosts `U` while the index names `U` and that lookup finds the
  contract. The node identity is never hosted.
* Every eligibility decision asks the hosting question: the routing of
  `messaging.message` and `messaging.receipt`, every mail operation and every
  mail method, and whether a sender is local when its message is fetched.
* The index authorizes nothing by itself. An expired contract stops routing
  and the mail operations, and the row and the stored mail stay.
* Only contracts this node provisioned are indexed. A hosting contract auth
  indexed from elsewhere is not served.

## Expiry

* Nothing renews a hosting contract. It lapses `ContractDuration` after this
  node signed it.
* A withdrawal whose delete fails keeps the index row. The mailbox is not
  served while the node runs. A restart mirrors the row again, and the mailbox
  is served until the deletion runs again.
* A delivery or a receipt admitted before the lapse completes. A delivery
  writes its row under the index guard, which a lapse does not close.
* After the lapse, a delivery and a receipt are answered `route_not_found`, so
  the receipt is dropped. The owner's mail operations and mail methods refuse
  the owner as they refuse any caller whose mailbox this node does not host —
  see [Operations](#operations). A mail method answers
  `not a messaging participant`.
* A `wait` parked before the lapse ends at its granted window with what it
  has.
* The index row and the stored mail stay.

## Delivery

* A send asks `mod.messaging.send_message_action` with the sender as actor and the
  recipient as `ToID`. A refusal answers `unknown recipient`, the same words as
  a recipient that does not exist.
* The sending node writes the outbox row, then routes a `messaging.message`
  query from the sender to the recipient on the node's own context.
* A recipient on another node is reached over a link as a relay query. The
  sending node finds the recipient's node through the recipient's hosted_app
  contract, which it must hold.
* The recipient's node asks `mod.messaging.receive_message_action` with the recipient
  as actor and the sender as `FromID`. A refusal accepts the query, reads the
  message, and answers `messaging.ErrNotAdmitted`.
* A read of the caller's own mailbox that hands out an inbox body stamps the
  row `read_at` and the sender's outbox row `fetched_at`. The `fetched_at`
  stamp is direct when this node hosts the sender, and otherwise one
  `messaging.receipt` query to the sender carries it.
* A receipt is admitted by the matching outbox row and asks no action.
* Delivery and receipt queries carry no origin. No operation is named `message`
  or `receipt`.
* The module takes a `messaging.message` or `messaging.receipt` query only over
  a link or from its own send path, which marks the query in `Extra`. A query
  with any other provenance is rejected before the hosting check, whatever its
  target. A query an agent's declared tool puts and a query a local app routes
  itself are such queries.

## Operations

* `create_mailbox`, `identity` and `delete_mailbox` refuse network and MCP
  origin. `create_mailbox` and `delete_mailbox` ask
  `mod.messaging.manage_mailbox_action`, and `identity` asks
  `mod.messaging.see_mailbox_action`.
* `send_message`, `list_messages`, `read_messages`, `wait` and `archive` refuse
  network and MCP origin.
* `send_message`, `wait` and `archive` ask `mod.messaging.hosted_mailbox_role`
  and refuse a caller whose own mailbox this node does not host.
  `list_messages` and `read_messages` refuse such a caller on its own mailbox.
* `send_message`, `list_messages`, `read_messages`, `wait` and `archive` accept
  the query first. A network or MCP origin is answered
  `origin not allowed: <origin>`. A refused caller is answered `not permitted`.
* `read_messages` answers `not permitted` to the zero identity and this node.
  `read_messages` answers `not a messaging participant` to a caller whose own
  mailbox this node does not host, once the request arrives.
* `send_message`, `wait` and `archive` act on the caller's own boxes. No
  argument names an owner.
* `list_messages` and `read_messages` act on the caller's own boxes unless they
  name another mailbox — see [Delegated read](#delegated-read).
* `wait` accepts the query before it parks. The park ends when a message
  arrives, when the granted window closes, or when the caller closes the
  channel.

## Delegated read

* `list_messages` takes the argument `mailbox`, a hex identity or an alias. A
  `messaging.read_messages_request` carries `Mailbox`. An absent mailbox, or
  one naming the caller, reads the caller's own mailbox.
* A mailbox naming another identity makes the call a delegated read. The checks
  run in this order: the caller is neither the zero identity nor this node, this
  node hosts the named mailbox, and auth grants
  `ReadMailboxAction{Actor: caller, MailboxID: mailbox}`. The caller needs no
  mailbox on this node.
* The module registers no rule for `mod.messaging.read_mailbox_action`. Another
  registered handler or the external authority the node names for the action
  grants a delegated read. A node with neither refuses every delegated read.
* No contract carries `mod.messaging.read_mailbox_action`. The action refuses
  every permit, constrained or not (astral-go `api/messaging`
  `ReadMailboxAction.ApplyConstraints`), so auth's chain walk passes no
  contract link for it, and auth asks the handlers and the external authority
  about the caller alone. The astral-go `ReadMailboxAction` doc comment holds
  the reason no contract carries the action.
* `authorizers.go` registers no handler for `send_message_action`,
  `receive_message_action` or `read_mailbox_action`; an external authority
  answers them.
* A refused `list_messages` is rejected before it is accepted.
* `read_messages` learns its mailbox from the request, which arrives after the
  query is accepted. A refused delegated read therefore ends the query with no
  answer.
* A delegated read never stamps. It writes no `read_at` and no
  `receipt_due_at`, sends no receipt, and writes no `fetched_at` on a local
  sender's row. The rule holds for the named messages and for replies under
  `children` `full` alike.
* The `messaging.Module` methods act on the owner's own mailbox. A request that
  names another mailbox is refused. mod/mcp's tools name no mailbox.

## Storage

* `messaging__messages` holds both boxes, one row per owner, box and id. The
  owner is the recipient of an inbox row and the sender of an outbox row.
* `seq` is the cursor the inbox listing and `wait` page by. The outbox and the
  archive are histories, read newest first, and refuse a nonzero `since`.

## Configuration

The config file for the module is `messaging.yaml`. The defaults:

```yaml
token_duration: 8760h
delivery_timeout: 15s
wait_default: 2m
wait_max: 15m
max_payload_bytes: 65536
max_read_bytes: 65536
```

* `token_duration` is the validity of a new participant's access token when
  `create_mailbox` names no `duration`.
* `delivery_timeout` bounds one delivery, one receipt, and the read of either
  on the answering side.
* A wait that names no window is granted `wait_default`. A wait that asks for
  more than `wait_max` is granted `wait_max`. Every answer names the granted
  window beside the time waited.
* `max_payload_bytes` bounds a message body, on the way out and on the way in.
* `max_read_bytes` bounds the message bodies one read answers. A body left out
  for the bound is marked truncated.
