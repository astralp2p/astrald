package log

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	logapi "github.com/astralp2p/astral-go/api/log"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*logapi.ListenAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *logapi.ListenAction](),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
