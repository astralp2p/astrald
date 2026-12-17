package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

func (mod *Module) holdsManagerRole(ctx *astral.Context, id *astral.Identity) bool {
	return mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(id)}})
}

func (mod *Module) holdsMemberRole(ctx *astral.Context, a authapi.Authorizable) bool {
	return mod.Auth.Authorize(ctx, &user.SwarmMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(a.Actor())}})
}
