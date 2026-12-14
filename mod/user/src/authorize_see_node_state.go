package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeNodeState grants reads of this node's state to the user
// identity, to this node itself, and to every ManageSwarmAction holder of this
// node's swarm, and to nobody else. A contract chain reaches it.
//
// note: the state is tree values and listings, the directory's alias map and
// filters, agent metadata, and the log stream (auth.SeeNodeStateAction).
// why ManageSwarmAction holders only: SeeNodeState was in the Privileged row
// of the authorizers matrix alone (operator, 2026-12-01), and every power of
// that row is ManageSwarmAction's (operator, 2026-12-14). The action covers
// the log stream, which records every caller's activity.
// why a chain reaches the holder clause: a ManageSwarmAction holder heads an
// app's contract chain for the powers of ManageSwarmAction (operator,
// 2026-12-08, 2026-12-14).
// note: tree.get reads /mod/auth/authorizers, whose assignments carry the
// bearer token this node presents to an external authorizer. A
// ManageSwarmAction holder reads that token too; a holder of SeeNodeState reads it by decision
// (operator, 2026-10-19).
func (mod *Module) AuthorizeSeeNodeState(ctx *astral.Context, a *auth.SeeNodeStateAction) bool {
	return mod.authorizeUserNodeOrSwarmManager(a.Actor())
}
