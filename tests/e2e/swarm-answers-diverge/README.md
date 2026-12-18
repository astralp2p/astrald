# swarm-answers-diverge

Two swarm_manager_role holders answer one request differently, and both answers reach
every node, with the contract that follows the Approval.

- **after** `adopt-node` (node1 the User's, node2 a Member) · **destroys**
  `true` — node3 joins with the `manage_swarm` power, so no test may admit
  node3 as a Member in this world afterwards. `swarm-admission-drop`
  continues the world.
- **roster** node1, node2 and node3. node1 holds the Membership of the claim,
  which carries both powers, node3 a Membership with swarm_manager_role the User
  gives it, node2 a Membership alone.
- **driver** `script.py` with the Go program `driver/` — the User on node1
  admits node3 with `powers=manage_swarm`, and the script waits until the
  three nodes list each other and link. The program registers an app on node2
  (`apphost.register`), which files a `RegisterIdentityRequest`. node2's
  `register_self_approve` is on, as the harness turns it on for every node, so
  node2 approves its own request, mints the app, and the register call
  returns. The program then has node1 approve the request and node3 decline
  it, each through `user.answer_request` as the node, and records the entry
  IDs of the request and of the Decline.
- **oracle** `verify.py` with the same program — within 90 s every one of the
  three nodes holds, in its own set of entries: the request of node2; an
  Approval of it by node1; the Decline by node3; exactly one signed contract
  that names the request and has node2 as its issuer, the app's result (its
  subject is the app's new identity), with both signatures; and node3's
  Membership with swarm_manager_role. Each node reports the request
  `fulfilled`. After 5 s the oracle reads the sets again, so an answer or a
  second contract that arrives late fails it.

## Why a registration and not a contract request

A ContractRequest has no op that files it until `apphost.request_contract`, so
the scenario uses the other request that a Privileged node may answer. It has
the same shape: Approval, Decline, and a contract that names the request. Once `request_contract` is in, the program can file a ContractRequest
for a clause both approvers hold, and the oracle then reads two proposals and
two contracts instead of one.

## Why the answers follow the result

No node approves another host's registration on its own, so node1 and node3
answer only through `user.answer_request`. node2 approves its own request at
once, so the contract follows node2's Approval, and node1's Approval and
node3's Decline come after it: an answer is not refused once the request has
its result. The oracle claims what holds in any order: every node holds the
Approval of node1, the Decline of node3 and the one contract, and the answers
never move the status. It does not count node2's own Approval.

## What it does not judge

- That the contract is indexed in each node's auth index. A set admits a
  contract only after it checks both signatures, so a contract in every set is
  one every node verified.
- That node2 refuses a Member's own approval of its registration. The in-process
  test `TestAnswerRequestOnMemberHostSwitchOffReportsNoPower` holds it.
