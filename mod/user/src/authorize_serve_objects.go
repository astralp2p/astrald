package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// todo: delete once mod/objects asks the actions of Authorizers.
func (mod *Module) serveObjectsAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*authapi.ServeObjectsAction](mod.AuthorizeServeObjects),
		authmod.ChainIssuer(authmod.Func[*authapi.ServeObjectsAction](mod.AuthorizeServeObjectsAsIssuer)),
	}
}

// why: an indexer receives the ID of every object added to or removed from an indexed repository.
func (mod *Module) AuthorizeServeObjects(ctx *astral.Context, a *authapi.ServeObjectsAction) bool {
	if a.Role != authapi.RoleIndexer || a.Actor().IsZero() {
		return false
	}
	return a.Actor().IsEqual(mod.Identity())
}

// why: an app takes a role through a contract this node signed for it.
func (mod *Module) AuthorizeServeObjectsAsIssuer(ctx *astral.Context, a *authapi.ServeObjectsAction) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
