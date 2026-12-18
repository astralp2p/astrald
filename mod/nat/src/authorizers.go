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
		authmod.ByRole[*user.SwarmMemberRole, *nat.TraverseAction](),

		authmod.Func[*nat.PunchAction](mod.isNode),
		authmod.Func[*nat.SeeHolesAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *nat.SeeHolesAction](),
		authmod.Func[*nat.ConfigureNatAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
