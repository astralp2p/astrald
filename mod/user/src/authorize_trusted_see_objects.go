package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) trustedSeeObjectsAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeTrustedSeeObjects))
}

// AuthorizeTrustedSeeObjects grants object reads to a holder of the trusted-member role acting as itself.
// note: this covers every object, the user's key and mnemonic stored on a software-key node included.
func (mod *Module) AuthorizeTrustedSeeObjects(ctx *astral.Context, a *authapi.SeeObjectsAction) bool {
	return mod.Auth.Authorize(ctx, &user.SwarmTrustedMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(a.Actor())}})
}
