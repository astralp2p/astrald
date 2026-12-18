# join-powers

A join or an adoption with a power hands the joiner the role the power names
and no other. A manager node that holds no key of the User admits a further
node and issues its membership. A word that is no power is refused before any
carrier is asked.

- **after** `adopt-node` (node1 holds the User's key, node2 is a Member) ·
  **destroys** `true` — four nodes join the swarm. `role-reads` continues the
  world and reads what these nodes may do.
- **roster** `node1`, `node2`, and five fresh nodes: `jp-trusted`,
  `jp-manager`, `jp-leaf`, `jp-adopted` and `jp-spare`.
- **driver** `script.py`:
  - `jp-trusted` joins through node1 asking for `manage_user_data`, and
    `jp-manager` joins through node1 asking for `manage_swarm`
    (`lib/swarm.py` `admit`);
  - `jp-leaf` joins through `jp-manager`, asking for no power, and
    `jp-manager`'s own node token answers the join;
  - `jp-manager`'s node token calls `user.adopt` for `jp-adopted` with
    `manage_user_data`;
  - `jp-spare` calls `user.join` through node1 with `trusted`, with `manager`
    and with `manage_swarm,owner`, and the User calls `user.adopt` for it with
    `trusted`.
- **oracle** `verify.py` — node1's set, read as the User, holds one membership
  per joined node, signed by both parties, equal to the one the driver was
  handed, with these roles and this issuer:

  | node | asked | issuer | roles |
  |------|-------|--------|-------|
  | `jp-trusted` | `manage_user_data` | node1's node key | member, trusted member |
  | `jp-manager` | `manage_swarm` | the User | member, manager |
  | `jp-leaf` | nothing | `jp-manager`'s node key | member |
  | `jp-adopted` | `manage_user_data` (adopted) | `jp-manager`'s node key | member, trusted member |

  node1 and `jp-manager` list the same six members, and `jp-spare` is no member
  and is not claimed. The four calls with a word that is no power answer
  `"<word>" is not a power`.

## Why these words

The two power words are `manage_user_data` and `manage_swarm`
(astral-go `user.PowerRole`). They grant the trusted-member role and the manager
role, the names the ticket gives them. `trusted` and `manager` are no power
word, so they are the unknown powers the refusal rows use.

## Why the issuers

A membership carries the member role and the highest power role named
(`NewMembership`). `proposeJoin` (`mod/user/src/join_filing.go`) makes the
carrier's node key the issuer when the carrier holds the manager role and the
join asks for no power or for `manage_user_data` alone, and the User the issuer
otherwise. So node1, which holds the manager role from `user.bootstrap`, issues
`jp-trusted`'s membership, the User issues `jp-manager`'s, and `jp-manager`,
once a member with the manager role, issues the two it carries. The swarm admits
a membership a manager issues only for the member and trusted-member roles
(`admitContract`, `mod/user/src/swarmstate/admit_contract.go`), so a manager
node never makes another manager.

## Why the answers differ in who signs

`lib/joinreq.py` `answer_join` reads the proposal the carrier filed and signs
as its issuer: `as=node` on node1 for `jp-trusted`, `as=user` for `jp-manager`.
For `jp-leaf` the carrier is `jp-manager`, so the answer goes to `jp-manager`
with its own node token: `user.answer_request` admits the local node token as
the node (`AnswerRequestAction`, `mod/user/src/authorizers.go`). `user.adopt`
called by a manager node's own token is approved by the node itself
(`approveJoin`, `mod/user/src/op_adopt.go`), unless it asks for the manager
power (`managerMayAdopt`).
