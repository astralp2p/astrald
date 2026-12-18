package tree

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	treeapi "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*treeapi.ReadAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *treeapi.ReadAction](),
		authmod.Func[*treeapi.WriteAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
