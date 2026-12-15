# join-restart-joiner

The User answers a join request while the joiner is down. The membership is
complete on the swarm's members before the joiner comes back.

- **after** `join-restart-carrier` (the request of `joiner` is open on `key` and
  on the restarted `carrier`) · **destroys** `true`: the last step continues the
  world · **restart** `joiner`.
- **driver** `script.py` — `joiner` calls `user.join` again through the restarted
  `carrier` and the client leaves after 8 s. The carrier finds the request in its
  set, so it still lists only the one recorded. The driver records the request and
  the number of restarts so far (`join_joiner_restart`).
- **while_down** `while_down.py` — with `joiner` stopped, the User answers the
  request on `key`, which holds the User's key, naming `as=user`
  (`lib/joinreq.py`), and the script
  waits until `carrier` lists the request fulfilled. The answer is the User's
  signature on the membership the carrier proposed; the joiner's own is in the set
  already.
- **oracle** `verify.py` —
  - `joiner` restarted once and reads itself `fresh`: nothing handed it the
    membership;
  - `key` and `carrier` each list exactly the recorded request, fulfilled, hold one
    membership of `joiner` signed by the User that names the request, and one
    signature of `joiner` on its proposal, within 60 s.

The last step, `join-complete`, calls `user.join` once more.
