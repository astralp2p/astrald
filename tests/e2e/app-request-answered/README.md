# app-request-answered

An app on a member node files `apphost.raise_app_request`, the request reaches every
member's swarm state, only a swarm manager's answer is admitted, the app reads the
answer through `user.follow_swarm_state`, and the op refuses what it must.

- **after** `swarm-roster-sync` (node1, the User's key node and the swarm manager from
  `user.bootstrap`; node2 and node3, members with no power) · **destroys** `true`: the
  app files 64 requests, the cap of one app (`maxOpenAppRequestsPerApp`,
  `mod/apphost/src/op_raise_app_request.go`), and they stay in every member's set until
  their hour is out.
- **driver** `script.py` — registers an app on node2 (which approves its own apps) and
  waits for node1 and node3 to hold its hosting contract. With the app's token the
  driver raises a request for node3 as the subject, waits for the three members to list
  it, then has node3 and node2 answer it (`user.answer_request` as the node, approving
  and declining) and node1 approve it. The app follows its swarm state until the
  approval shows. The app then files a request for a subject that is no one, one with an
  intent of 65 bytes, one with a non-ASCII intent, 63 more valid ones, and one over the
  cap. Every outcome goes into the `app_request` fact as the node answered it.
- **oracle** `verify.py` — judges the recorded answers and reads each node's own state.

## What the oracle checks

| claim | expected, from the code |
|-------|-------------------------|
| node1 holds the manager role, node2 and node3 do not | the memberships in node1's set; `user.bootstrap` gives the User's key node both powers |
| every member lists the one request, filed by the app, `open`, signed, within an hour | `SwarmKinds` adds `appRequestKind` (`mod/apphost/src/swarm_kinds.go`); the sync copies it; `NewAppRequest` sets the window to `user.RequestTimeout` |
| it reads `open` after the approval | `appRequestKind` ends with `ResultEntry` and no `SwarmResultKind` names it, so nothing ends an AppRequest |
| node2 and node3 are refused `no power`, whether they approve or decline | `AnswerKinds` asks `SwarmManagerRole` of the signer (`mod/apphost/src/swarm_kinds.go`); `AnswerAs` answers `usermod.ErrNoPower` (`mod/user/src/answer.go`, `mod/user/errors.go`) |
| node1's approval is admitted, signed by node1, and every member comes to hold it and no other answer | the same role check passes for node1 |
| the app's follow lists its request and node1's approval | `seesAppEntry` lets an app see an Approval of its request by the User or a manager (`mod/apphost/src/authorizers.go`) |
| a subject that is no one and two bad intents answer `invalid app request`, and file nothing | `AppRequest.ValidBody` refuses a zero `Subject` and an intent of 0 or over 64 printable ASCII bytes; the op answers `ErrInvalidAppRequest` |
| request 64 is filed, request 65 answers `too many open app requests`, the set holds 64 | `openAppRequests` counts the app's requests whose Timeout has not passed; the op answers `ErrTooManyOpenAppRequests` at `maxOpenAppRequestsPerApp` |

The member's answers go first so that the refusal is the role's: both members hold the
request when they answer, or the node would say it has no such request.

Expiry has its own test, `app-request-expired`.
