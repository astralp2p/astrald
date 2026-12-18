# join-restart-carrier

The carrier of a pending join restarts. The request of the joiner survives: the
carrier's SwarmState loads from its own VFS, and the request is still open.

- **after** `join-pending-setup` (`key`, `carrier` and `joiner`; the request of
  `joiner` is open) · **destroys** `true`: the chain's later steps continue the
  world · **restart** `carrier`.
- **driver** `script.py` — reads the one open request of `joiner` on `carrier`
  and records it with the number of restarts so far (`join_carrier_restart`).
- **oracle** `verify.py` —
  - `carrier` restarted once and reads itself `claimed` under the same issuer,
    `key`, the manager node that carried its join for no power;
  - `carrier` and `key` each list exactly the recorded request of `joiner`, open,
    and `carrier` holds one signature of `joiner` on the proposal of its membership;
  - `key` and `carrier` list each other as linked, within 60 s.

The next step, `join-restart-joiner`, calls `user.join` again through the
restarted `carrier`.
