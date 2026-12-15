package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// authorizeUserOrNode allows the user identity and this node's own identity, and
// nobody else.
//
// why: the rule objectsAuthorizer applies, shared by the node-wide actions
// that grant no sibling by default. This node's own identity is in the rule
// because a session with the node's token acts as it, which is how the CLI and
// the step-by-step setup reach these ops; a token-less local caller is promoted
// to it too (core/router.go), within apphost's gate. Any other
// identity reaches them through a signed contract.
//
// why: a zero actor is refused first. The user identity is nil on an unclaimed
// node, and Identity.IsEqual reports a zero identity equal to nil.
//
// why no Privileged clause here: Shell, ConfigureNodeState and AdminManageApps
// share this rule, and no power covers them. An action whose matrix row admits
// Privileged nodes calls authorizeUserNodeOrPrivileged from its own handler
// (AuthorizeAdminNetwork, AuthorizeSeeNodeState, AuthorizeUseBlueprints,
// AuthorizeSeeObjects, AuthorizeSeeSwarm).
func (mod *Module) authorizeUserOrNode(actor *astral.Identity) bool {
	if actor.IsZero() {
		return false
	}
	return actor.IsEqual(mod.Identity()) || actor.IsEqual(mod.node.Identity())
}

// authorizeUserNodeOrPrivileged allows the user identity, this node's own
// identity and every ManageSwarmAction holder of this node's swarm (a
// Privileged node, see AuthorizeManageSwarm), and nobody else.
//
// why a rule of its own: the node-wide actions whose matrix row admits
// Privileged nodes share it, and the actions of authorizeUserOrNode stay
// without the Privileged clause.
// note: the handlers that call it are registered without NodeLocal, so a
// Privileged node heads an app's contract chain for these actions (operator,
// 2026-12-08). A Trusted node and a Member are refused.
func (mod *Module) authorizeUserNodeOrPrivileged(ctx *astral.Context, actor *astral.Identity) bool {
	return mod.authorizeUserOrNode(actor) || mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(actor)})
}
