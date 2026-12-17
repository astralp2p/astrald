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
		// todo: one ByRole[SwarmMemberRole] row per action once contract validation refuses these clauses.
		authmod.NodeLocal(authmod.Func[*nodes.ResolveEndpointsAction](mod.holdsMemberRole)),
		authmod.NodeLocal(authmod.Func[*nodes.MigrateSessionAction](mod.holdsMemberRole)),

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

func (mod *Module) holdsMemberRole(ctx *astral.Context, a authapi.Authorizable) bool {
	return mod.Auth.Authorize(ctx, &user.SwarmMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(a.Actor())}})
}
