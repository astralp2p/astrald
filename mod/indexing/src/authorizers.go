package indexing

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	indexingapi "github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*indexingapi.RegisterIndexerAction](mod.isNode),
		authmod.NodeLocal(authmod.Func[*indexingapi.ManageIndexingAction](mod.isNode)),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
