package user

import (
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeServiceDiscovery allows the user identity to discover every service,
// and every Privileged node of this node's swarm to discover every service on
// this node. It refuses every other identity. A contract chain reaches it.
//
// why Privileged only: ServiceDiscovery is in the Privileged row of the
// authorizers matrix alone (operator, 2026-12-01).
// why a chain reaches the Privileged clause: a Privileged node heads an app's
// contract chain for the rights of its matrix row (operator, 2026-12-08).
// why on this node only: a node answers for the discovery of its own services,
// as the member rule this clause replaces did.
// why this node's own identity is refused before the tier, though it is
// Privileged on a claimed node, unlike authorizeUserOrNode: a local caller
// carrying no identity is promoted to it (core/router.go), so granting the node
// would let any unauthenticated local process discover every service.
// note: an app or a node discovers a service through a signed contract carrying
// a DiscoveryScope.
func (mod *Module) AuthorizeServiceDiscovery(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	actor, node := a.Actor(), mod.node.Identity()
	if mod.authorizeUser(actor) {
		return true
	}
	return !actor.IsEqual(node) && a.NodeID.IsEqual(node) && mod.AtLeast(actor, user.TierPrivilegedMember)
}
