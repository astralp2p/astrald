package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// seeSwarmAuthorizers returns the three rules of SeeSwarm.
//
// why one list: the tests register the same handlers on a real auth module, so
// a change here reaches them.
func (mod *Module) seeSwarmAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.SeeSwarmAction](mod.AuthorizeSeeSwarm),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeMemberSeeSwarm)),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeManagerSeeSwarm)),
	}
}

// AuthorizeSeeSwarm allows the swarm's user, this node and every
// ManageSwarmAction holder of this node's swarm to read the swarm's state. A
// contract chain reaches it. AuthorizeMemberSeeSwarm adds every current member of this node's
// swarm acting as itself, and AuthorizeManagerSeeSwarm the appointed manager.
//
// why the user: the policy is AuthorizeInfo's. SeeSwarm covers three reads
// beside user.info, and those three were unauthorized entirely.
// why this node: an app reads the swarm on its host through the node→app
// contract its registration wrote, control-plane included, and a local caller
// carrying no identity is promoted to this node's identity (core/router.go).
// why a chain reaches the holder clause: every member reads the swarm
// (operator, 2026-12-08), and a ManageSwarmAction holder heads an app's
// contract chain for the powers of ManageSwarmAction (operator, 2026-12-08,
// 2026-12-14). A Member and a ManageUserDataAction holder read the swarm as
// themselves alone.
// why only on a claimed node: an unclaimed node has no swarm to read.
func (mod *Module) AuthorizeSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.ActiveContract() != nil && mod.authorizeUserNodeOrSwarmManager(a.Actor())
}

// AuthorizeMemberSeeSwarm allows every current member of this node's swarm,
// with or without a management contract, to read the swarm's state.
// seeSwarmAuthorizers registers it NodeLocal.
//
// why every member: a sibling pulling the alias asks user.info as itself
// (sync.go), every member follows the swarm state through
// user.follow_swarm_state (authorizers matrix, operator 2026-12-08) and reads
// its files with vfs.read (AuthorizeMemberSwarmStateRead), and
// user.exchange_membership asks SeeSwarm once it has added the caller's
// membership.
// why NodeLocal: a membership clause answers for the member acting as itself,
// never for a contract's issuer (authorizers ticket, operator 2026-12-08). Asked at every hop, it would let any member sign
// mod.user.see_swarm_action to any identity, an app it hosts included, and that
// subject would read the swarm here.
func (mod *Module) AuthorizeMemberSeeSwarm(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.IsSwarmMember(a.Actor())
}

// AuthorizeAdminSwarm allows the swarm's user and every ManageSwarmAction
// holder other than this node to change what the swarm holds
// (authorizeUserOrSwarmManager).
//
// why holders: a ManageSwarmAction holder adds and expels nodes (c9_addnodes,
// operator 2026-12-14).
//
// why narrower than SeeSwarm, which grants the whole local swarm: a member holds
// no right to change the swarm, so granting the swarm here would let any member
// expel every other node.
//
// why this node's own identity is not in the grant, unlike objectsAuthorizer:
// a local caller carrying no identity is promoted to it, so including it would
// let any unauthenticated local caller expel. Managing the swarm from
// the command line requires the user's identity or a holder's.
// note: user.expel signs the Expulsion with the user key, so a holder expels
// only on a node that holds it (a ManageSwarm holder's expel: pending operator
// decision).
func (mod *Module) AuthorizeAdminSwarm(ctx *astral.Context, a *user.AdminSwarmAction) bool {
	return mod.ActiveContract() != nil && mod.authorizeUserOrSwarmManager(a.Actor())
}

// objectsAuthorizer authorizes T, one of the object actions StoreObjects and
// AdminObjects, for the user identity and this node itself, and for nobody
// else. LoadDependencies registers it for each of the two.
//
// why no node of the swarm: object writes and destructive calls belong to the
// user and this node (authorizers matrix, operator 2026-12-01). A sibling
// writes through a signed contract, or pushes with objects.push, which asks no
// action (mod/objects/src/op_push.go).
// why this node's own identity: a session with the node's token acts as it,
// and a local caller carrying no identity is promoted to it (core/router.go).
// That is how the CLI and apphost reach these ops, and how the
// user-provisioning ceremony stores the derived user key on an unclaimed node
// before any user or swarm exists.
// note: AuthorizeSeeObjects answers the object reads.
// note: widening StoreObjects or AdminObjects to siblings is a decision the
// node's operator makes, not a default (operator, 2026-12-08).
func objectsAuthorizer[T auth.ActionObject](mod *Module) authmod.Func[T] {
	return func(_ *astral.Context, a T) bool {
		return mod.authorizeUserOrNode(a.Actor())
	}
}
