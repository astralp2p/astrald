package fs

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	fsapi "github.com/astralp2p/astral-go/api/fs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.NodeLocal(authmod.Func[*fsapi.AttachPathAction](mod.isNode)),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
