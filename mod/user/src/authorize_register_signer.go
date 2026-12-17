package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// todo: delete once mod/crypto asks the actions of Authorizers.
func (mod *Module) registerSignerAuthorizer() authmod.TypedHandler {
	return authmod.ChainIssuer(authmod.Func[*authapi.RegisterSignerAction](mod.AuthorizeRegisterSignerAsIssuer))
}

// why: a signer app claims its keys through a contract this node signed for it.
func (mod *Module) AuthorizeRegisterSignerAsIssuer(ctx *astral.Context, a *authapi.RegisterSignerAction) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
