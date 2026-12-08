package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeNodeState grants reads of this node's state to the user identity
// and to this node itself. AuthorizePrivilegedSeeNodeState adds a Privileged
// sibling.
//
// note: the state is tree values and listings, the directory's alias map and
// filters, agent metadata, and the log stream (auth.SeeNodeStateAction).
//
// why no other tier is in the grant: the action covers the log stream, which
// records every caller's activity, and SeeNodeState is in the Privileged row
// alone (matrix, operator 2026-12-01). Any other sibling reaches these ops
// through a signed contract.
func (mod *Module) AuthorizeSeeNodeState(ctx *astral.Context, a *auth.SeeNodeStateAction) bool {
	return mod.authorizeUserOrNode(a.Actor())
}
