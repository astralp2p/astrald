# authorizer-answers — node1 does what an external authority app answers

`auth.set_authorizer` assigns an external authority to an action type. node1
asks it last, after its modules and the contract chain, about the caller and
about the issuers of contracts that lead to it (`mod/auth/src/authorize.go`);
the apps here hold no such contract. With an `astral://<identity>:<op>`
endpoint the authority is an app on the network: node1 sends it the action as a
query, and only an `ack` back allows (`external_astral_authorizer.go`).
`authorizers-persist` checks that the assignments survive a restart and asks
no question; this test asks one.

- **env** node · **start** `bootstrap-user-software-key`'s world · **saves** —
  (it leaves three apps on node1 and no authorizer)
- **driver** `script.py` — as the User, register three apps: the authority,
  `probe` and `other`. The authority serves `test.authorizer_answers.decide`
  on the test host (`host_listener`), logs each question it gets and answers
  `ack` for the apps its policy names and an identity, which is no `ack`, for
  the rest. Both apps call `nodes.links`, which asks
  `mod.nodes.see_links_action` of its caller and passes the node, the User and
  a swarm manager only. They call it four times: with no authorizer; after
  node1's own token set the authorizer, with the policy allowing `probe`; with
  the policy allowing no one; and after the policy allows `probe` again and
  node1's token removed the authorizer. Each round records what each app got
  and how many questions the authority had been asked.
- **oracle** `verify.py` — the default answer is `not permitted` and asks no
  authority; with the authorizer set, `probe` gets the links and `other` is
  refused, and the authority was asked once about each, by node1; with the
  policy empty `probe` is refused, having been asked about; after the removal
  both are refused and nothing more was asked; and node1 itself, asked as the
  oracle, lists no authorizer for the action and refuses both apps again.

## What the four rounds each rule out

- Round 1 is the control. The refusals of the later rounds say something only
  because the same call, by the same apps, is refused by default.
- Round 2 shows an allow and a deny of one authority at once, for two apps
  that hold the same nothing, so the answer decides and not the action.
- Round 3 flips the app that was allowed. A node that cached the first answer
  would still allow `probe`.
- Round 4 allows `probe` again and removes the authorizer. A node that kept
  asking would allow `probe`, and the question count would grow.

## Why these apps and this op

An app holds the hosting role and no clause for the action, so the walk finds
nothing and reaches the authority. `nodes.links` is read-only and answers on a
node with no links. `auth.set_authorizer` takes the node's own token
(`mod.auth.manage_authorizer_action`).

## Why a 5 s bound

The default bound of one question is 250 ms (astral-docs
`auth.set_authorizer`). The question crosses a listener on the test host, so
the driver sets a bound a loaded host meets; a question that ran out of time
reads as a refusal, and the counts would show it.
