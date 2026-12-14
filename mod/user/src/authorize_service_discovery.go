package user

import (
	"github.com/astralp2p/astral-go/api/services"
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
// and every ManageSwarmAction holder of this node's swarm to discover every
// service on every node. It refuses every other identity, this node included.
// A contract chain reaches it.
//
// why ManageSwarmAction holders only: ServiceDiscovery was in the Privileged
// row of the authorizers matrix alone (operator, 2026-12-01), and every power
// of that row is ManageSwarmAction's (operator, 2026-12-14).
// why a chain reaches the holder clause: a ManageSwarmAction holder heads an
// app's contract chain for the powers of ManageSwarmAction (operator,
// 2026-12-08, 2026-12-14).
// why every node: every node of the swarm reads the same management contracts,
// and a host filters the offerings it carries from another node with this rule
// (mod/services callerView), so the chain a ManageSwarmAction holder heads
// reaches the services of every node.
// why this node's own identity is refused before Holds, though it holds
// ManageSwarmAction once claimed, unlike authorizeUserOrNode: a local caller
// carrying no identity is promoted to it (core/router.go), so granting the node
// would let any unauthenticated local process discover every service.
// note: an app or a node discovers a service through a signed contract carrying
// a DiscoveryScope.
func (mod *Module) AuthorizeServiceDiscovery(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	actor := a.Actor()
	if mod.authorizeUser(actor) {
		return true
	}
	return !actor.IsEqual(mod.node.Identity()) && mod.Holds(actor, manageSwarmAction)
}

// AuthorizeServiceDiscoveryAsIssuer allows this node, as the issuer of a
// contract, every service on every node while it holds ManageSwarmAction.
// serviceDiscoveryAuthorizers registers it ChainIssuer, so it admits the
// subject of a contract this node signed and never this node as the caller.
//
// why: AuthorizeServiceDiscovery refuses this node, so without this clause a
// chain that a ManageSwarmAction holder heads would hold on every node but its
// own.
func (mod *Module) AuthorizeServiceDiscoveryAsIssuer(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	node := mod.node.Identity()
	return a.Actor().IsEqual(node) && mod.Holds(node, manageSwarmAction)
}
