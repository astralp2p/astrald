package user

import (
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) serviceDiscoveryAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscovery),
		authmod.ChainIssuer(authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscoveryAsIssuer)),
	}
}

// AuthorizeServiceDiscovery allows the user, and a holder of the manager role other than this node, to discover
// every service on every node.
// why not this node: a local caller carrying no identity is promoted to it (core/router.go).
func (mod *Module) AuthorizeServiceDiscovery(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	actor := a.Actor()
	if mod.isUser(ctx, actor) {
		return true
	}
	return !actor.IsEqual(mod.node.Identity()) && mod.holdsManagerRole(ctx, actor)
}

// AuthorizeServiceDiscoveryAsIssuer allows this node, as the issuer of a contract, every service while it holds the
// manager role.
func (mod *Module) AuthorizeServiceDiscoveryAsIssuer(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	node := mod.node.Identity()
	return a.Actor().IsEqual(node) && mod.holdsManagerRole(ctx, node)
}
