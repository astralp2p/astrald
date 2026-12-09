# adopt-refusals

After: adopt-node (node1 and node2, one User), with `ar-joiner`, a fresh node
this test alone names. `ar-joiner` calls `user.join` for a name nothing carries,
the zero identity (by the name `anyone` and by its 66 zeros) and itself, and
node2, a member, calls it through node1. Each is a refusal the op answers
before it asks a carrier: `unknown identity`, `zero identity`,
`cannot join self` and `node already claimed` (OpJoin, `admitJoin`). Then
`ar-joiner` joins through node1 and the User declines its request with
`user.answer_request`.

A Decline moves nothing: the request stays open until its hour passes
(`user.RequestTimeout`), the call of the joiner keeps waiting, and the node
stays unclaimed. The oracle reads node1's set for exactly one open request of
`ar-joiner`, the one the Decline names, and for that one Decline. An expiry is
out of reach of a test; the unit tests of `mod/user` hold it. The oracle then
reads the swarm itself: the identities node1 and node2 list are exactly what
they were before, and each node's active contract is the same object.

The driver records the pre-state, the answers and the decline as facts; the
oracle reads the post-state live. No node of the swarm is restarted or
destroyed, so the world stays usable for later tests. `ar-joiner` is left
unclaimed, linked to node1, with its request open on node1.
