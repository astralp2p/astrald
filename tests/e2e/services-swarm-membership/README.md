# services-swarm-membership

An open `reach=swarm` follow on node1 tracks the swarm member set: a node that
joins after the follow opened contributes its offering, and the offering is
removed when the node is expelled. The follow is never reopened.

- **env** node · **start** `two-nodes` · **destroys** — `ssm_late` is expelled.
- **driver** `script.py` — links the fresh node `ssm_late` to node1, then runs
  `services-swarm/driver` in `membership` mode: a follow on node1, the join of
  `ssm_late` through node1 with the User answering there
  (`tests/e2e/internal/swarm` `JoinAndAnswer`), and its expulsion.
- **oracle** `verify.py` — both steps held.

## What it does not judge

The scenario used to admit a second node, `ssm_expiry`, with a membership
that expires after 90 seconds, and to judge that the follow shows its offering
until the expiry and drops it within 15 seconds after it. A join gives every
membership the same validity, a year (`DefaultContractValidity`), and the
op that took a pre-signed membership of any validity and the pushed contract
that carried a short one are gone. These steps are therefore not judged:

- `short_member_reaches_open_follow`: the follow shows the offering of a member
  whose membership expires within minutes;
- `expiry_removes_from_open_follow`: the follow drops that offering within 15 s
  after the expiry.

`services-follow-member-leaves`, which judged the same expiry and the member's
rejoin with a second membership, is deleted for the same reason. The in-process
tests of `mod/user/src/swarm_members_test.go` (`TestExpiryEmitsOneMemberLeft`,
`TestExpiryUsesLatestContractPerSubject`, `TestRepublishKeepsOneTimer`) still
judge that the node republishes its member set when the earliest membership
expires. Restoring the E2E steps needs a way to join a node with a short
membership.

Spec: `.ai/system/protocols/services/ops/services.discover.md`,
`.ai/system/protocols/user/types/mod.user.swarm_member_left.md`.
