# admission-policies — the contract accept policy refuses, and admits nothing it refused

The contract accept policy of `node-policies.md` refuses with its own text: by
config value and through a stored delegate that cannot decide. Every other
test runs the harness's accepting policies, so none of these refusal paths
runs anywhere else. The swarm join and swarm invite policies are not tested
here: `user.join` asks neither, since a join goes through a carrier
(`user.carry_join`) and the user's answer. `apphost.register` asks no policy:
an approval in SwarmState decides it (`app-register-*`).

- **env** node · **start** `null` · **saves** — · a guard: it destroys nothing.
- **config** — `invitee` rejects every contract. An override replaces a module
  key whole, so a policy it leaves unnamed falls back to the module default.
- **driver** `script.py` — links acceptor with invitee, then:
  - on `acceptor`, with a contract accept delegate that answers the wrong
    object (invitee's `user.info`), claims step by step to
    `user.accept_contract` (refused), clears the delegate and accepts the same
    contract (the control);
  - on `invitee`, claims step by step to `user.accept_contract` under its
    config's `reject_all` (refused);

  Every answer, its error class and its node text go into the `admission`
  fact.
- **oracle** `verify.py` — every refusal is a `RemoteError` whose text is
  exactly the policy's documented one, and every control was answered. Then,
  with each node's own token: invitee stays `fresh`, and acceptor is claimed
  by its own User with no contract accept delegate.

## Why each assertion

- **The exact text.** A timeout, a lost route or a codec failure also leaves
  the caller with nothing. Only the policy's own text says the policy
  decided.
- **The controls.** A refusal beside an op that fails for everyone proves
  nothing; each refused op is answered once in the same run.
- **The wrong-object delegate.** A delegated policy that cannot get a
  decision must refuse; admitting on a fault would open the node to anyone
  who can break its delegate.
- **The node states.** A refusal that still claimed the node would read as a
  pass from the caller's side alone.
- **The `nil` delegate.** Clearing a delegate restores the config value.

## Why its own nodes

The refusals need a policy the rest of w0 does not run. The two roster names
are this test's alone, so their config overrides join w0 without forking it,
and the accepting policies of every other node stay as they are.
