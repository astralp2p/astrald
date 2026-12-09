package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeUseBlueprints grants reading and registering this node's blueprints
// to the user identity, to this node itself, and to every Privileged node of
// this node's swarm, and to nobody else. A contract chain reaches it.
//
// why Privileged only: UseBlueprints is in the Privileged row of the
// authorizers matrix alone (operator, 2026-12-01). The action registers a
// blueprint, which fixes a type's wire shape for every caller of this node.
// why a chain reaches the Privileged clause: a Privileged node heads an app's
// contract chain for the rights of its matrix row (operator, 2026-12-08).
// note: an app this node hosts holds the action as itself through apphost's
// own handler.
func (mod *Module) AuthorizeUseBlueprints(ctx *astral.Context, a *auth.UseBlueprintsAction) bool {
	return mod.authorizeUserOrNode(a.Actor()) || mod.AtLeast(a.Actor(), user.TierPrivilegedMember)
}
