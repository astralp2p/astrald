package nat

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		// todo: one ByRole[SwarmMemberRole] row once contract validation refuses this clause.
		authmod.NodeLocal(authmod.Func[*nat.TraverseAction](mod.holdsMemberRole)),

		authmod.Func[*nat.PunchAction](mod.isNode),
		authmod.Func[*nat.SeeHolesAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *nat.SeeHolesAction](),
		authmod.Func[*nat.ConfigureNatAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}

func (mod *Module) holdsMemberRole(ctx *astral.Context, a authapi.Authorizable) bool {
	return mod.Auth.Authorize(ctx, &user.SwarmMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(a.Actor())}})
}
