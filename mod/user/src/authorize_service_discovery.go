package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// serviceDiscoveryAuthorizers returns the two rules of ServiceDiscovery.
//
// why one list: the tests register the same handlers on a real auth module, so
// a change here reaches them.
func (mod *Module) serviceDiscoveryAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscovery),
		authmod.ChainIssuer(authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscoveryAsIssuer)),
	}
}

// AuthorizeServiceDiscovery allows the user identity to discover every service,
// and every Privileged node of this node's swarm to discover every service on
// every node. It refuses every other identity, this node included. A contract
// chain reaches it.
//
// why Privileged only: ServiceDiscovery is in the Privileged row of the
// authorizers matrix alone (operator, 2026-12-01).
// why a chain reaches the Privileged clause: a Privileged node heads an app's
// contract chain for the rights of its matrix row (operator, 2026-12-08).
// why every node: every node of the swarm reads the same contracts, and a host
// filters the offerings it carries from another node with this rule
// (mod/services callerView), so the chain a Privileged node heads reaches the
// services of every node.
// why this node's own identity is refused before the power, though it is
// Privileged on a claimed node, unlike authorizeUserOrNode: a local caller
// carrying no identity is promoted to it (core/router.go), so granting the node
// would let any unauthenticated local process discover every service.
// note: an app or a node discovers a service through a signed contract carrying
// a DiscoveryScope.
func (mod *Module) AuthorizeServiceDiscovery(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	actor := a.Actor()
	if mod.authorizeUser(actor) {
		return true
	}
	return !actor.IsEqual(mod.node.Identity()) && mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: authapi.NewAction(actor)})
}

// AuthorizeServiceDiscoveryAsIssuer allows this node, as the issuer of a
// contract, every service on every node while it is Privileged.
// serviceDiscoveryAuthorizers registers it ChainIssuer, so it admits the
// subject of a contract this node signed and never this node as the caller.
//
// why: AuthorizeServiceDiscovery refuses this node, so without this clause a
// chain that a Privileged node heads would hold on every node but its own.
func (mod *Module) AuthorizeServiceDiscoveryAsIssuer(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	node := mod.node.Identity()
	return a.Actor().IsEqual(node) && mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: authapi.NewAction(node)})
}
