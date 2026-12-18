package dir

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	dirapi "github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*dirapi.ListAliasesAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *dirapi.ListAliasesAction](),
		authmod.Func[*dirapi.ApplyFiltersAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *dirapi.ApplyFiltersAction](),
		authmod.Func[*dirapi.SetAliasAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
