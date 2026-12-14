package user

import (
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
// why no management clause here: Shell, ConfigureNodeState and AdminManageApps
// share this rule, and no management contract holds them. An action that a
// ManageSwarmAction holder holds calls authorizeUserNodeOrSwarmManager from its
// own handler (AuthorizeAdminNetwork, AuthorizeSeeNodeState,
// AuthorizeUseBlueprints, AuthorizeSeeSwarm), and object reads add the
// ManageUserDataAction clause (AuthorizeSeeObjects).
func (mod *Module) authorizeUserOrNode(actor *astral.Identity) bool {
	if actor.IsZero() {
		return false
	}
	return actor.IsEqual(mod.Identity()) || actor.IsEqual(mod.node.Identity())
}

// authorizeUserNodeOrSwarmManager allows the user identity, this node's own
// identity and every ManageSwarmAction holder of this node's swarm (Holds), and
// nobody else.
//
// why a rule of its own: every power of the former Privileged row is
// ManageSwarmAction's (operator, 2026-12-14), the node-wide actions of that
// row share it, and the actions of authorizeUserOrNode stay without the
// holder clause.
// note: the handlers that call it are registered without NodeLocal, so a
// ManageSwarmAction holder heads an app's contract chain for these actions
// (operator, 2026-12-08). A Member and a ManageUserDataAction holder are
// refused.
func (mod *Module) authorizeUserNodeOrSwarmManager(actor *astral.Identity) bool {
	return mod.authorizeUserOrNode(actor) || mod.Holds(actor, manageSwarmAction)
}
