package user

import (
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeServiceDiscovery allows the user identity to discover every service,
// and refuses every other identity.
//
// why no node of the swarm: a Member keeps connectivity only, and discovery is
// Privileged only in the authorizers matrix (operator, 2026-12-01).
// todo: admit Privileged nodes (authorizers phase 3).
// why this node's own identity is not in the rule, unlike authorizeUserOrNode: a
// local caller carrying no identity is promoted to it (core/router.go), so
// granting the node would let any unauthenticated local process discover every
// service.
// why: a zero actor is refused first. The user identity is nil on an unclaimed
// node, and Identity.IsEqual reports a zero identity equal to nil.
// note: an app or a node discovers a service through a signed contract carrying
// a DiscoveryScope.
func (mod *Module) AuthorizeServiceDiscovery(ctx *astral.Context, a *services.ServiceDiscoveryAction) bool {
	actor := a.Actor()
	return !actor.IsZero() && actor.IsEqual(mod.Identity())
}
