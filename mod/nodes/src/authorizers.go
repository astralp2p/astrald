package nodes

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.ByRole[*user.SwarmMemberRole, *nodes.ResolveEndpointsAction](),
		authmod.ByRole[*user.SwarmMemberRole, *nodes.MigrateSessionAction](),

		authmod.Func[*nodes.SeeLinksAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *nodes.SeeLinksAction](),
		authmod.Func[*nodes.SeeSessionsAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *nodes.SeeSessionsAction](),

		authmod.Func[*nodes.ManageLinksAction](mod.isNode),
		authmod.Func[*nodes.ManageEndpointsAction](mod.isNode),
		authmod.Func[*nodes.ManageSessionsAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
