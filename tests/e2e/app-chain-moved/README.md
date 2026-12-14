# app-chain-moved

An app that moves to another node gets its access back through a fresh request
on its new host.

- **after** `app-chain-reach` · **destroys** `true` — its chains stay in every
  set.
- **roster** node1 to node4. node1 holds the three contracts of the claim
  (a Membership, ManageSwarm and ManageUserData), node2, node3 and node4 are
  Members.
- **driver** `script.py` with the Go program `driver/` — node4 stores a bait
  object. The app registers on node2 and each step below is a fact:
  - `old_request_answered`, `old_read_through_chain`: the app asks node2 for
    SeeObjects, the User approves the request on node1, and the app reads the
    bait from node4 through node1 → node2 → app.
  - the move: node3 registers an app under the same name, which mints a new
    identity (`moved_is_a_new_identity`), since the key of the old app stays
    with node2.
  - `moved_refused_before_request`: node4 refuses the bait to the new identity.
    The chain of the old app gives it nothing. The driver retries any failure
    but a refusal.
  - `moved_request_answered`, `moved_request_is_fresh`: the new identity calls
    `apphost.request_contract` on node3. The User approves on node1 a request
    that node3 filed, and the call returns the contract from node3 to the new
    identity.
  - `moved_read_through_chain`: the new identity reads the bait from node4.
- **oracle** `verify.py` with the same program — every step held, and in every
  one of the four sets of entries both chains: the request that the host filed,
  an Approval of it by node1, one host link from node1 to the host and one app
  link from the host to the app, both naming the request and signed by both
  parties. A host link carries SeeObjects at delegation 1, an app link at
  delegation 0, and an app link expires no later than its host link. No
  contract of the set names an app but the contracts of its own host, so no
  contract of node2 names the moved app, and none of node1 names either app.
  The oracle then runs the story again with fresh apps, holds each step of that
  run, and judges the sets for both chains of it.

## What a move is

An app's key never leaves its host, so an app that runs on another node is a
new identity there. It starts with no permit, whatever its old identity held.
Its new host files a request for it, and the User approves it on a ManageSwarm
node, as for any app of a Member host (`app-chain-reach`, Why the User answers).
The driver approves each request with `user.answer_request` on node1, through
the session's User token. The old chain stays in the sets, since the set only
grows, and lapses with its expiry. The scenario holds that the old chain is
still in every set; it does not judge whether the old identity can still read,
which the expiry and the expulsion of its host decide.

## Why the object read

The scenario asks for what a chain reaches today and a node answers on its own:
`objects.read` asks node4 for SeeObjects of the caller, relayed through the
host of the app. See `app-chain-reach`, which holds the same read and the same
refusal for an app that stays.

## What it does not judge

- That node4 refuses a moved app whose chain lacks the host link. The in-process
  test `TestAppCallRefusedWithoutHostLink` holds it.
- The speed of the sync. Every wait is bounded by 60 s.
