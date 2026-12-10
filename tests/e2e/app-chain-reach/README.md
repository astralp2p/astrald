# app-chain-reach

An app on a Member node reads an object of another node once the User approves
its request on a Privileged node, and no contract from the User or from a
Privileged node names the app.

- **after** `swarm-four-siblings` · **destroys** `true` — the apps it registers
  and the contracts they request stay in every set, and `app-chain-moved`
  continues the world.
- **roster** node1, node2 and node3. node1 holds the Privileged membership of
  the claim, node2 and node3 are Members.
- **driver** `script.py` with the Go program `driver/` — node2 registers two
  apps, the app and a control app, and node3 stores a bait object. Each step
  below is a fact:
  - `refused_before_request`: the app reads the bait from node3 and node3
    refuses it. The driver retries any failure but a refusal, so a route the
    sync has not made yet is not read as one.
  - `request_answered`: the app calls `apphost.request_contract` on node2 for
    SeeObjects. The User approves the request with `user.answer_request` on
    node1, through the session's User token, and the call returns the contract
    from node2 to the app, which names the request and carries the permit at
    delegation 0.
  - `read_through_chain`: the app reads the bait from node3, and the bytes are
    the object.
  - `control_refused`: the control app, which asked for nothing, is refused the
    bait after the chain exists.
- **oracle** `verify.py` with the same program — every step held, and in every
  one of the three sets of entries: the request that node2 filed for the app, an
  Approval of it by node1, one host link from node1 to node2 and one app link
  from node2 to the app, both naming the request and signed by both parties.
  The host link carries SeeObjects at delegation 1, the app link at delegation
  0, and the app link expires no later than the host link. No contract of the
  set names the app but the contracts of node2. The oracle then runs the story
  again with two fresh apps, holds each step of that run, and judges the sets
  for its chain too.

## Why the object read

A read of node3's object is what a chain reaches today and a node answers on
its own: `objects.read` asks node3 for SeeObjects of the caller, which is the
app, relayed through node2. node3 allows the app only through the chain, since
the Member-wide SeeObjects row is gone: node2 is a Member, so its link to the
app heads nothing, and the Privileged clause of SeeObjects answers for node1
on every node. The check runs on node3, which neither answered the request nor
signed a link, so the contracts reach it through the swarm state alone.

A ServiceDiscovery permit is not requested: no node approves one yet. Its
handler decides by the node that is asked, and the approver asks it with no
target (`TestPrivilegedNodeAnswersChainableActionsOnly`).

## Why the User answers

node1 answers on its own only the request of a Privileged filer. The host link
names its filer with delegation 1, so an automatic answer to the request of a
Member would give node2 the Privileged row on every node, the User's key object
included. The request of node2 therefore waits for the User, and node1 writes
the Approval, the host link and its signature when the User asks it to. The
in-process tests `TestReactorLeavesMemberFilerToTheUser` and
`TestMemberCannotReadUserKeyByFilingARequest` hold that node1 does not answer on
its own.

## Why the control app

The control app is hosted by the same node2, and node2 holds the host link for
the app's request by the time the control app is asked. The refusal shows that
the host link does not open every app of its host: only the app link the host
signs for the app does.

## What it does not judge

- That node3 refuses an app whose chain lacks the host link. The in-process
  test `TestAppCallRefusedWithoutHostLink` holds it, with the contract of the
  host to its app in the auth index and no link from node1 to node2 in the set.
- That a refused read is the refusal of node3's authorizers and not of a node
  on the way. The step after it, the same read allowed, shows the route and
  the caller are sound, so the change between the two is the chain.
- The speed of the sync. Every wait is bounded by 60 s, and a read that
  succeeds late is no failure.
