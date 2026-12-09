package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeNodeState grants reads of this node's state to the user
// identity, to this node itself, and to every Privileged node of this node's
// swarm, and to nobody else. A contract chain reaches it.
//
// note: the state is tree values and listings, the directory's alias map and
// filters, agent metadata, and the log stream (auth.SeeNodeStateAction).
// why Privileged only: SeeNodeState is in the Privileged row of the
// authorizers matrix alone (operator, 2026-12-01). The action covers the log
// stream, which records every caller's activity.
// why a chain reaches the Privileged clause: a Privileged node heads an app's
// contract chain for the rights of its matrix row (operator, 2026-12-08).
// note: tree.get reads /mod/auth/authorizers, whose assignments carry the
// bearer token this node presents to an external authorizer. A Privileged
// node reads that token too; a holder of SeeNodeState reads it by decision
// (operator, 2026-10-19).
func (mod *Module) AuthorizeSeeNodeState(ctx *astral.Context, a *auth.SeeNodeStateAction) bool {
	return mod.authorizeUserOrNode(a.Actor()) || mod.AtLeast(a.Actor(), user.TierPrivilegedMember)
}
