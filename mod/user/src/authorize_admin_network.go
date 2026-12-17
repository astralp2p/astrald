package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// todo: delete once the network modules ask the actions of Authorizers.
func (mod *Module) AuthorizeAdminNetwork(ctx *astral.Context, a *auth.AdminNetworkAction) bool {
	return mod.authorizeUserNodeOrPrivileged(ctx, a.Actor())
}
