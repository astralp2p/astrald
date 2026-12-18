# app-chain-reach

An app on a Member node reads an object of another node once the User approves
its request on a Privileged node, and no contract from the User or from a
Privileged node names the app. No app discovers a private service of that node,
the app with the read chain included, while the User does.

- **after** `swarm-four-siblings` · **destroys** `true` — the apps it registers
  and the contracts they request stay in every set, and `app-chain-moved`
  continues the world.
- **roster** node1, node2 and node3. node1 holds the Membership of the claim,
  which carries both powers, node2 and node3 are Members.
- **driver** `script.py` with the Go program `driver/` — node2 registers two
  apps, the app and a control app, and node3 stores a bait object. Each step
  below is a fact:
  - `refused_before_request`: the app reads the bait from node3 and node3
    refuses it. The driver retries any failure but a refusal, so a route the
    sync has not made yet is not read as one.
  - `request_answered`: the app calls `apphost.request_contract` on node2 for
    ReadObject. The User approves the request with `user.answer_request` on
    node1, through the session's User token, and the call returns the contract
    from node2 to the app, which names the request and carries the clause at
    delegation 0.
  - `read_through_chain`: the app reads the bait from node3, and the bytes are
    the object.
  - `control_refused`: the control app, which asked for nothing, is refused the
    bait after the chain exists.
  - `discovery_user_finds`: node3 advertises a private provider of a service of
    its own. The User, through node1, discovers it with `reach=swarm` and finds
    the provider alone, complete, with nothing not granted.
  - `discovery_hidden_after_chain`: the app, which holds the read chain, runs
    the same discovery: the outcome shows no provider and names the service in
    `services.not_granted`. The chain grants reads, not discovery.
  - `discovery_control_hidden`: the control app, which asked for nothing, gets
    the same outcome.
- **oracle** `verify.py` with the same program — every step held, and in every
  one of the three sets of entries: the request that node2 filed for the app, an
  Approval of it by node1, one host link from node1 to node2 and one app link
  from node2 to the app, both naming the request and signed by both parties.
  The host link carries ReadObject at delegation 1, the app link at delegation
  0, and the app link expires no later than the host link. No contract of the
  set names the app but the contracts of node2. The oracle then runs the story
  again with two fresh apps, holds each step of that run, and judges the sets
  for its chain too.

## Why the object read

A read of node3's object is what a chain reaches today and a node answers on its
own: `objects.read` asks node3 for ReadObject of the caller, which is the app,
relayed through node2. node3 allows the app only through the chain, since node2
is a Member, which holds no ReadObject on node3, so its link to the app heads
nothing, and node1, a manager, holds ReadObject on every node by the trusted
member role (`mod/user` authorizers) and passes it down the chain. The check
runs on node3, which neither answered the request nor signed a link, so the
contracts reach it through the swarm state alone.

The one request is for ReadObject, and the chain the oracle judges in every set
is that request's.

## What the discovery steps judge now

The story used to ask a second request of the app, for a `DiscoverService`
clause scoped to the provider's service, and to hold that the app then found the
provider through its chain while the control did not. No contract grants an app
`DiscoverServiceAction` any more: only the User and a swarm manager hold it, at
hop 0 (`mod/user/src/authorizers.go`, `mod/services/src/authorizers.go`), so a
request for the clause ends with "no power". The request, the discovery through
the chain and the chain's grant of discovery are no longer tested.

What stays is the negative: node3 shows a private provider only to a caller
permitted its service (`callerView.sees`, `mod/services/src/visibility.go`),
which an app never is, so a read chain opens no discovery for the app, and the
control stays blind as before. The User, who is permitted every service, finds
the provider, so the hidden result is the app's standing and not a dead route.
The provider is private because an open one is shown to every swarm caller.

## Why the User answers

node1 answers on its own only the request of a Privileged filer. The host link
names its filer with delegation 1, so an automatic answer to the request of a
Member would give node2 a Privileged node's standing on every node, the User's
key object included. The request of node2 therefore waits for the User, and
node1 writes the Approval, the host link and its signature when the User asks
it to. The in-process tests `TestReactorLeavesMemberFilerToTheUser` and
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
