# swarm-answers-diverge

Two ManageSwarm nodes answer one request differently, and both answers reach
every node, with the contract that follows the Approval.

- **after** `adopt-node` (node1 the User's, node2 a plain member) ·
  **destroys** `true` — node3 claims itself from the User's words, so it holds
  the User's key and the contracts of a claim, and no test may admit node3 as
  a plain member in this world afterwards. `swarm-admission-drop` continues
  the world.
- **roster** node1, node2 and node3. node1 and node3 each hold the three
  contracts of a claim (a Membership, a ManageSwarmAction and a
  ManageUserDataAction contract), node2 a Membership alone.
- **driver** `script.py` with the Go program `driver/` — the script reads the
  User's words on node1 (`user.mnemonic`), claims node3 with them
  (`user.bootstrap`), has the User on node1 introduce node3
  (`user.introduce`), and waits until the three nodes list each other and
  link. The program registers an app on node2 (`apphost.register`), which
  files a `RegisterIdentityRequest` and waits for its result. node1 approves
  it on its own, node2, a plain member that may not approve its own
  registration, mints the app on that Approval, and the register call
  returns. The program then has node3 decline the request through
  `user.answer_request`, and records the entry IDs of the request and of the
  Decline.
- **oracle** `verify.py` with the same program — within 90 s every one of the
  three nodes holds, in its own set of entries: the request of node2; an
  Approval of it by node1; the Decline by node3; exactly one signed contract
  that names the request and has node2 as its issuer, the hosted_app contract
  node2 issues the app as the request's result, with both signatures; and
  node3's Membership and ManageSwarmAction contract from the User. Each node
  reports the request `fulfilled`. After 5 s the oracle reads the sets again,
  so an answer or a second contract that arrives late fails it.

## Why a restore from the words and not a join

No op gives a member a management contract after it joined (`user.grant`:
pending operator decision), so a claim is the one way node3 holds
ManageSwarmAction. It also puts the User's key on node3; the program acts as
node3 with node3's own token.

## Why a registration and not a contract request

A ContractRequest has no op that files it until `apphost.request_contract`, so
the scenario uses the other request that a ManageSwarm node answers on its
own. It has the same shape: Approval, Decline, and a contract that names the
request. Once `request_contract` is in, the program can file a ContractRequest
for a permit both approvers hold, and the oracle then reads two proposals and
two contracts instead of one.

## Why the Decline may stand beside an Approval

node3 holds ManageSwarmAction, so its reactor approves a registration on its
own as soon as the request reaches it, and it may do so before the Decline.
The Decline is a different entry and stays beside the Approval of the same
node. The oracle
claims what holds in both orders: every node holds the Approval of node1, the
Decline of node3 and the contract, and the answers never move the status. It
does not require node3 to have written no Approval.

## What it does not judge

- That the contract is indexed in each node's auth index. A set admits a
  contract only after it checks both signatures, so a contract in every set is
  one every node verified.
- That node2 refuses a plain member's own approval of its registration. The
  in-process test `TestAnswerRequestOnMemberHostSwitchOffReportsNoPower`
  holds it.
