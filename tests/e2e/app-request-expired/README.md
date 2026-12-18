# app-request-expired

A request nobody answered in its window reads `expired` in `user.swarm_requests`, and an
answer to it is refused, while an answer to an open request of the same app is admitted.

- **after** `adopt-node` (node1, the User's key node and the swarm manager, and node2, a
  member) · **restart** `node2` · **destroys** `true`: the scene adds a member and an app
  to the swarm.
- **driver** `script.py` with the Go program `driver/` — plants into node2's
  `/swarmstate` folder, with `vfs.write` as the holder of node2's token: a Membership of a
  throwaway host (signed by the User, through node1's token, and by the host), the
  hosting contract of the host to a throwaway app, and two requests the app files for
  node1, one filed 90 minutes ago and one filed now. The runner restarts node2, so its
  set loads and admits the files at once.
- **oracle** `verify.py` — node1 and node2 list the old request `expired` and the new one
  `open`; node1, the manager, is refused `request expired` when it approves or declines
  the old one, as itself and as the User; node1 approves the new one; no node holds an
  answer to the old one.

## Why a plant

The window of a request is an hour and no knob changes it:

- `user.RequestTimeout` is a constant of astral-go (`api/user/swarm_request.go`), both the
  default and the most a request may last (`ValidRequestTimeout`);
- `NewAppRequest` sets the Timeout to `user.RequestDeadline(now)`, and
  `apphost.raise_app_request` takes only a subject and an intent
  (`mod/apphost/src/op_raise_app_request.go`);
- no module config key (`mod/user` has none for requests; apphost's `Config` has none).

A request that reads expired is therefore one filed more than an hour ago. Its app
signs it with its own key, which only the node that minted the app holds, and the
harness cannot sign as a node, so the program plants a throwaway app and the throwaway
member that hosts it. A set never reads the clock to admit an entry
(`AdmitAnchored`, `mod/user/src/swarmstate/anchors.go`), so every node holds the old
request. No op adds an arbitrary entry: see `tests/e2e/internal/swarmplant`.

## What the code says

- `Store.EachRequest` reads a request `expired` once `!now.Before(Timeout)` and no result
  fulfills it (`mod/user/src/swarmstate/status.go`); `user.swarm_requests` calls it at
  the time of the call (`mod/user/src/op_swarm_requests.go`).
- `AnswerAs` refuses `!now.Before(timeout)` with `usermod.ErrRequestExpired`, before it
  asks for any power (`mod/user/src/answer.go`), so the refusal of the old request is
  the window's whatever node1's role.
- An answer moves no status (`status.go`), so the new request stays `open` after node1's
  approval, as in `app-request-answered`.
