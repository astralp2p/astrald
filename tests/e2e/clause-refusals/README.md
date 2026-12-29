# clause-refusals — both contract ops refuse the clauses the clause rule refuses

`auth.sign_contract` and `apphost.request_contract` apply one rule to the
clauses they are given, `auth.ValidateClause` in astral-go. The first applies
it to a contract it is asked to sign, the second, as "requested", to each
clause an app asks its host for. A refused clause answers `invalid clause:
<type>: <detail>` (`invalid contract: invalid clause: ...` from the signer),
before the signer rule is asked and before anything is filed.

- **env** node · **start** `bootstrap-user-software-key`'s world · **saves** —
  (it leaves three apps on node1: two with no clause and one holding
  ReadObject)
- **driver** `script.py` — as the User, register three apps. For each of eight
  clauses, ask `auth.sign_contract` for a User-to-User contract with that
  clause alone, and, as the first app, ask `apphost.request_contract` for it:
  a member role at Delegation 1, the hosting role at Delegation 1, a member
  role at Delegation 0, an unknown type, a bare `role_check`, an action that
  takes no constraints with one, an action that needs constraints with none
  (`vfs.read_action`), and a clause with no type. List the requests open for
  the first app. Then the controls: sign a contract with a ReadObject clause
  and have the User grant the second app ReadObject (`lib/clauses.py`
  `grant`). Last, the clause of a derived action
  (`mod.services.advertise_service_action`): sign it, and have the third app
  ask for it.
- **oracle** `verify.py` — both controls worked; every refusal reads as the
  rule's own text and as neither the signer guard (`authorize ...`) nor a
  missing key (`sign as ...`); the member role at Delegation 0 is signed and
  refused by the request; the derived action is signed and its request is
  refused as one no approver can grant; node1, asked as the User, holds no open
  request for the first app or the third.

## What the six cells of the ticket read at this revision

The ticket named three refused kinds, each at both ops. Read from the code and
astral-docs `protocols/auth/README.md` ("Kinds of type"), they are:

| kind | `auth.sign_contract` | `apphost.request_contract` |
|------|----------------------|----------------------------|
| role at Delegation above 0 | `a role is not delegable` | `a role is not requestable`: the op zeroes Delegation first, then refuses every role, so a role at Delegation 0 is refused the same |
| derived action | signed: every registered action may be a clause | `no approver can grant it` |
| a type the node does not know | `unknown type` | `unknown type` |

The derived action is not a kind the clause rule refuses. "Every registered
action type may be a clause" (astral-docs, auth); a clause that no chain root
answers signs and grants nothing. `apphost.request_contract` refuses it by a
check of its own: it files only what an approver can grant. This test pins
both. The same table has more refusals than the ticket's three
(a bare `role_check`, constraints the action takes not, constraints it needs,
no type), and the test covers each at both ops, since one rule serves both.

## Why a role at Delegation 0 is in the table

It is the control that makes Delegation the cause of the first row at
`auth.sign_contract`: the same role at Delegation 0 is signed. At
`apphost.request_contract` it shows the other half: a role is refused whatever
its Delegation, because an app never requests a role.

## Why the controls have an app of their own

The refused requests that a broken rule would file count against the first
app's cap of four open requests. The control asks as another app, so a broken
rule reads as accepted clauses and not as a failed control.

## Why the refusal text is exact

A refusal that reads `timeout` or `not permitted` leaves the caller holding the
same nothing as a clause refusal. The oracle requires the rule's own text, and
for the signer that it is not a guard refusal: the contract's parties are the
User, who may sign both.
