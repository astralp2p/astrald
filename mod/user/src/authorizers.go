package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeSwarm allows the swarm's user, this node, and Trusted and
// Privileged members to read the swarm's state. A contract chain reaches it.
//
// why the user: the policy is AuthorizeInfo's. SeeSwarm covers three reads
// beside user.info, and those three were unauthorized entirely.
// why this node: a local caller carrying no identity is promoted to this
// node's identity (core/router.go), and control-plane and other apps holding a
// host-to-app SeeSwarm contract read the swarm through it.
// why Trusted and above: they keep the swarm reads every member held before
// the tiers, including across a contract chain, until phase 2 narrows them.
// note: a Member reads the swarm through AuthorizeMemberSeeSwarm, which no
// chain reaches.
func (mod *Module) AuthorizeSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	actor := a.Actor()
	ac := mod.ActiveContract()
	if ac == nil || actor.IsZero() {
		return false
	}
	return actor.IsEqual(ac.Issuer) || actor.IsEqual(mod.node.Identity()) || mod.tierAtLeast(actor, user.TierTrusted)
}

// AuthorizeMemberSeeSwarm allows a member of any tier to read the swarm's state
// as itself. addAuthorizers registers it NodeLocal.
//
// why: a sibling pulling the alias asks user.info as itself (sync.go), and
// user.list_expelled and the SwarmState sync ops read the swarm at every tier
// (matrix, operator 2026-12-08).
func (mod *Module) AuthorizeMemberSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.authorizeMember(a.Actor())
}

// authorizeMember reports whether actor holds a membership of any tier on a
// claimed node. It is the one predicate of the node-local Member clauses.
func (mod *Module) authorizeMember(actor *astral.Identity) bool {
	return !actor.IsZero() && mod.ActiveContract() != nil && mod.tierAtLeast(actor, user.TierMember)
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
// itself, and to Trusted and Privileged members. A contract chain reaches it.
//
// why Trusted and above: a node shows the objects in its repositories to the
// siblings whose tier sees files (matrix, operator 2026-12-01). A host
// authorizes its own caller, then asks its peers as itself, and a peer trusts
// that decision (mod.auth.see_objects_action spec).
// why no Member: a Member keeps connectivity only, so it reads no sibling's
// objects (operator, 2026-12-08).
// why this node's own identity is granted: a local caller with no identity is
// promoted to the node (core/router.go), so the node reads back on an unclaimed
// node the objects it just stored there, before any user or swarm exists.
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *auth.SeeObjectsAction) bool {
	return mod.authorizeUserOrNode(a.Actor()) || mod.tierAtLeast(a.Actor(), user.TierTrusted)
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
