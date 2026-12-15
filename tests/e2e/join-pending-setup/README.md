# join-pending-setup

A node asks to join a swarm, nobody answers, and the client that asked leaves.
The request stays open on the carrier and on the node that holds the User's key.

- **world** its own (`destroys`): `key`, `carrier` and `joiner`. `join-restart-carrier`,
  `join-restart-joiner` and `join-complete` continue it.
- **roster** `key`, `carrier`, `joiner`.
- **driver** `script.py` — `key` claims a User with generated words; `carrier`
  joins through `key` and the User answers on `key` with the User's token,
  naming `as=user` (`lib/joinreq.py`); `joiner` calls `user.join` through `carrier`, which waits
  for the User, and the client leaves after 8 s. The driver records the User,
  the User's token and the three identities (`join_pending`).
- **oracle** `verify.py` — `key` and `carrier` each list exactly one join request
  of `joiner` (`user.swarm_requests`), open and the same one, hold one signature of
  `joiner` on the proposal of its membership and no membership of it; `joiner` reads
  itself `fresh`: it has no manager and no ownership history.

The signature of `joiner` is what lets the User's answer complete the membership
while `joiner` is away. Design:
https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
