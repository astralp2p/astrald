# manager-answers — the appointed manager answers requests on its node

The appointed manager of a node answers SwarmState requests there with
`user.answer_request`, and `as` names the key the answer is signed with: the
User's for a join, the node's for a contract request by default. A query from
another node and an app that is not the manager answer nothing.

- **env** node · **start** `null` · **saves** — · **destroys** `true` — the
  manager claims ma1 from new words, ma2 joins it, and ma3's join request
  stays open with the User's Decline.
- **roster** ma1, ma2 and ma3, fresh.
- **driver** `script.py` — appoint a manager on ma1 with
  `sys.register_manager` and ma1's token, and claim ma1 as the manager with
  `user.bootstrap` from new words, so ma1 holds the User's key and
  ManageSwarmAction. Then: (1) ma2 calls `user.join` through ma1, and the
  manager finds the request with `user.swarm_requests` and approves it
  `as=user`; (2) an app registers on ma2 and asks it for SeeObjects with
  `apphost.request_contract`, and the manager approves the request with no
  `as`; (3) ma3 calls `user.join` through ma1, and the manager approves it
  `as=node`; (4) the manager declines ma3's request `as=user`; (5) ma2 sends
  `user.answer_request` for ma3's request to ma1 over the link with its own
  token, and an app registered on ma1, not the manager, approves it. The
  driver records each answer or refusal, the User and the two request IDs
  (`manager_answers`).
- **oracle** `verify.py` — (1) the manager's answer is a signature whose
  Signer is the User, and ma2's membership carries it; (2) ma1 and ma2 list
  the app's request `fulfilled`, and each holds ma1's Approval of it, the
  host link ma1 → ma2 and the app link ma2 → app, once each; (3) the approval
  `as=node` answered `no power`; (4) the decline answered the User's Decline;
  (5) the answer over the link answered `origin not allowed: network`, and
  the other app's `no power`. ma1 holds no Approval of ma3's request, no
  Decline but the User's, no signature of the User on ma3's membership and
  no membership of ma3. The oracle reads each set again 5 s later.

## What this proves that the node tests do not

`mod/user/src/answer_manager_node_test.go` drives the same answers through
the Go client in one process. This drives them as control-plane does: the
manager's own token over apphost, `as` in the query string, and the JSON form
of every answer, with ma2's query crossing a real link.

## Why the manager claims the node

A manager is appointed only on a fresh node, and the claim by the manager
keeps the appointment (`manager-setup`). The claim also gives ma1 the User's
key and ManageSwarmAction, so one node answers a join `as=user` and a
contract request with the node key.

## What it does not judge

- A node whose user key only a signer binding holds, such as a Coldcard's:
  `TestManagerApprovesJoinWithBoundUserKey` holds it.
- The manager on a plain member: `TestManagerOnPlainMemberHasNoPower` holds
  it.
