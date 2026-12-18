# chain-root-roles

A chain whose root holds the trusted-member role grants its action one hop
above its subject, and the same chain whose root holds the member role alone
grants nothing. node1 serves its bait to node2 through a link from a trusted
root, and refuses it to `jp-leaf` through a link from a plain root.

- **after** `role-reads` (the world of `join-powers`) · **restart** `node2` · **destroys** `true` — the
  scene adds two throwaway members and their links to every set of the world,
  so every roster lists them afterwards.
- **roster** node1, node2, `jp-trusted`, `jp-manager`, `jp-leaf`. Only node1,
  node2 and `jp-leaf` take part; node2 and `jp-leaf` are Members, and a Member
  holds no ReadObject on node1.
- **driver** `script.py` with the Go program `driver/`:
  - node2 and `jp-leaf` each register an app, and the app asks its host for
    ReadObject with `apphost.request_contract`. No one answers. The host files
    the request and the call is ended as soon as it names the request's ID.
  - each node reads the bait of node1 and is refused (`refused_before`);
  - the driver makes two throwaway roots. The User, through its token on node1,
    admits both as members, the first with the trusted-member role and the
    second with the member role alone. Each root answers the request of one
    host as an approver would: its Approval, its proposal of the link to the
    host with ReadObject at delegation 1, and its signature on it. The trusted
    root answers node2's request, the plain root `jp-leaf`'s;
  - the driver plants those entries, with `vfs.write` and node2's token, into
    node2's `/swarmstate` folder (`tests/e2e/internal/swarmplant`). The runner
    restarts node2, so its set admits the files at once.
- **oracle** `verify.py` with the same program — within 2 minutes node1's set
  holds both memberships with exactly their roles, and one link from each root
  to its host that names the host's request, carries ReadObject at delegation
  1 and is signed by both parties. node2 then reads the bait from node1, and
  `jp-leaf` is refused it with the rejection a refusal reads like.

## Why a planted link

The apphost flow cannot make this chain: a node builds the app's link only from
a host link whose issuer may approve the request (`hostLink`,
`mod/apphost/src/react_chain.go`), and `mayApprove` needs the manager role
(`mod/user/src/authorizers.go`), which holds the trusted-member role too. A
manager is the only root the flow produces, which is the chain `app-chain-reach`
asserts. A trusted-member root and a member root are both real roots of the
walk, since the roles come from Memberships and nothing but the approval rule
keeps them from signing a link, so the test builds their links the way a
swarm-state peer could carry them, as `swarm-admission-drop` does.

The link goes to the host node itself and not to an app: node2 signs its side
alone, as the subject of a link that answers a request it filed
(`subjectSigner`, `mod/user/src/react_subject_signer.go`), and a node assembles
each proposal that both parties signed (`assembler`,
`mod/user/src/react_assembler.go`). No node key signs in the test.

## What decides

node1 asks `ReadObjectAction` for node2 (`objects.read`,
`mod/objects/src/op_read.go`). node2 holds no such role, so the walk follows the
link from the root with `hopsBelow` 1. There `ByRole[SwarmTrustedMemberRole,
ReadObjectAction]` answers above the caller only because the trusted-member
role is marked `ChainRoot()` (`mod/auth/by_role.go`), and it holds when the
root holds that role: through its Membership with the User as issuer. The plain
root holds the member role alone, so no handler answers for it and the walk
ends. The refusal is the root's, not the route's: node1 holds the plain root's
link and its Membership in the same set, and node2 reads through the same node.

## What it does not judge

- That the link is refused at hop 0: a Member holds no ReadObject, and
  `refused_before` and `swarm-authz-matrix` hold that.
- That an app reads through such a chain. The app link needs the host's signature
  and the host signs it only for an approver that may approve the request.
