package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// seeSwarmAuthorizers returns the two rules of SeeSwarm.
//
// why one list: the tests register the same handlers on a real auth module, so
// a change here reaches them.
func (mod *Module) seeSwarmAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.SeeSwarmAction](mod.AuthorizeSeeSwarm),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeMemberSeeSwarm)),
	}
}

// AuthorizeSeeSwarm allows the swarm's user and this node to read the swarm's
// state. A contract chain reaches it. AuthorizeMemberSeeSwarm adds every
// current member of this node's swarm acting as itself.
//
// why the user: the policy is AuthorizeInfo's. SeeSwarm covers three reads
// beside user.info, and those three were unauthorized entirely.
// why this node: an app reads the swarm on its host through the node→app
// contract its registration wrote, control-plane included, and a local caller
// carrying no identity is promoted to this node's identity (core/router.go).
// why only on a claimed node: an unclaimed node has no swarm to read.
// todo: a Privileged clause that a chain reaches, so a Privileged node heads
// an app's SeeSwarm chain (authorizers ticket, phase 3).
func (mod *Module) AuthorizeSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.ActiveContract() != nil && mod.authorizeUserOrNode(a.Actor())
}

// AuthorizeMemberSeeSwarm allows every current member of this node's swarm, of
// any tier, to read the swarm's state. seeSwarmAuthorizers registers it
// NodeLocal.
//
// why every tier: a sibling pulling the alias asks user.info as itself
// (sync.go), and every member follows the swarm state through
// user.follow_swarm_state and user.read_swarm_state_entry (authorizers matrix,
// operator 2026-12-08).
// why NodeLocal: membership is a tier clause, and a tier clause answers for the
// member acting as itself, never for a contract's issuer (authorizers ticket,
// operator 2026-12-08). Asked at every hop, it would let any member sign
// mod.user.see_swarm_action to any identity, an app it hosts included, and that
// subject would read the swarm here.
func (mod *Module) AuthorizeMemberSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.IsSwarmMember(a.Actor())
}

// AuthorizeAdminSwarm allows the swarm's user to change what the swarm holds,
// and nobody else.
//
// why: the policy is AuthorizeAdopt's and AuthorizeExpel's, carried over
// unchanged — the active contract's issuer alone.
//
// why narrower than SeeSwarm, which grants the whole local swarm: membership is
// granted on request today, so granting the swarm here would let a node it
// admitted expel every other one.
//
// why this node's own identity is not in the grant, unlike AuthorizeAdminObjects:
// a local caller carrying no identity is promoted to it, so including it would
// let any unauthenticated local caller adopt and expel. Managing the swarm from
// the command line requires the user's identity, which is what it required
// before this change.
func (mod *Module) AuthorizeAdminSwarm(ctx *astral.Context, a *user.AdminSwarmAction) bool {
	ac := mod.ActiveContract()
	return ac != nil && a.Actor().IsEqual(ac.Issuer)
}

// AuthorizeSeeObjects grants object reads to the user identity, to this node
// itself, and to every member of the local swarm.
//
// why the swarm is in the grant: a node shows the objects in its repositories to
// its swarm peers by default. A host authorizes its own caller, then asks its
// peers as itself, and a peer trusts that decision (mod.auth.see_objects_action spec).
//
// why this node's own identity is granted: a local caller with no identity is
// promoted to the node (core/router.go), so the node reads back on an unclaimed
// node the objects it just stored there, before any user or swarm exists.
//
// note: a Trusted or Privileged node also reads objects as itself through
// AuthorizeTrustedSeeObjects, which no chain reaches.
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *auth.SeeObjectsAction) bool {
	return mod.authorizeUserOrNode(a.Actor()) || slices.ContainsFunc(mod.LocalSwarm(), a.Actor().IsEqual)
}

// AuthorizeStoreObjects grants object writes to the user identity and to this
// node itself, and to nobody else.
//
// why: the ops StoreObjects covers had no authorization at all, so there is no
// policy to carry over. An app holding no permits is refused, which is the point.
//
// why the swarm is not in the grant: the swarm held it for objects.push, which
// asks no action (mod/objects/src/op_push.go). A sibling writes through a
// signed contract.
//
// why this node's own identity is granted: a local caller carrying no identity is
// promoted to it (core/router.go), which is how the CLI and apphost reach these
// ops — including the user-provisioning ceremony, which stores the derived user
// key on an unclaimed node before any user or swarm exists.
func (mod *Module) AuthorizeStoreObjects(ctx *astral.Context, a *auth.StoreObjectsAction) bool {
	return mod.authorizeUserOrNode(a.Actor())
}

// AuthorizeAdminObjects grants destructive object calls to the user identity and to
// this node itself, and to nobody else.
//
// why: a sibling attaching a repository to a host directory is the defect this
// action was added to close, and a swarm membership is granted on request today, so
// granting the swarm here would leave that path open. This node's own identity is in
// the grant because a session with the node's token acts as it, which is how
// the CLI reaches these ops; a token-less local caller is promoted to it too
// (core/router.go), within apphost's gate.
//
// Widening this to siblings is a decision the node's operator makes, not a default.
// Replacing the handler with a root rule and contract-issued grants is stage 2.
func (mod *Module) AuthorizeAdminObjects(ctx *astral.Context, a *auth.AdminObjectsAction) bool {
	return mod.authorizeUserOrNode(a.Actor())
}
