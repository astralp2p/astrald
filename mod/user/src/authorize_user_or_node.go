package user

import (
	"github.com/astralp2p/astral-go/astral"
)

// note: the user is nil on an unclaimed node, and a zero identity equals nil.
func (mod *Module) authorizeUserOrNode(actor *astral.Identity) bool {
	if actor.IsZero() {
		return false
	}
	return actor.IsEqual(mod.Identity()) || actor.IsEqual(mod.node.Identity())
}

func (mod *Module) authorizeUserNodeOrPrivileged(ctx *astral.Context, actor *astral.Identity) bool {
	return mod.authorizeUserOrNode(actor) || mod.holdsManagerRole(ctx, actor)
}
