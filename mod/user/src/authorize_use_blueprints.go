package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeUseBlueprints grants reading and registering this node's blueprints
// to the user identity and to this node itself.
// AuthorizePrivilegedUseBlueprints adds a Privileged sibling.
//
// why no other tier is in the grant: the action registers a blueprint, which
// fixes a type's wire shape for every caller of this node, and UseBlueprints is
// in the Privileged row alone (matrix, operator 2026-12-01). Any other sibling
// reaches the blueprint ops through a signed contract.
func (mod *Module) AuthorizeUseBlueprints(ctx *astral.Context, a *auth.UseBlueprintsAction) bool {
	return mod.authorizeUserOrNode(a.Actor())
}
