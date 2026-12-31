package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*authapi.ManageAuthorizerAction](mod.isNode),
		authmod.Func[*authapi.AskAuthorizationAction](mod.isNode),
		authmod.Func[*shellapi.SudoAction](isSelf),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}

// why: an actor that arrives zero would equal the zero identity that "anyone" and the empty name resolve to.
func isSelf(_ *astral.Context, a *shellapi.SudoAction) bool {
	return !a.AsID.IsZero() && a.Actor().IsEqual(a.AsID)
}
