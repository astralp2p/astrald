# join-complete

The joiner collects the membership the User signed while it was down, and the
swarm holds one request and one membership for the whole chain.

- **after** `join-restart-joiner` (the User answered; `carrier` lists the request
  fulfilled; `joiner` is fresh) · **destroys** `true`: it claims `joiner`.
- **driver** `script.py` — `joiner` calls `user.join` through `carrier` once more.
  The call asks for no answer: `carrier` holds the membership and hands it over.
  It ends with a membership of `joiner` issued by the User that names the
  recorded request.
- **oracle** `verify.py` — within 60 s, `joiner` reads itself `claimed` under the
  User (`carrier` under `key`, the manager node that carried its join for no
  power) and `key`, `carrier` and `joiner` each list the same three members;
  each holds exactly the recorded request, fulfilled, one membership of `joiner`
  signed by the User that names it, and one signature of `joiner` on its proposal.

A restart of either side and three calls of `user.join` filed no second request:
every call reattached to the first.
