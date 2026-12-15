package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeObjects grants object reads to the user identity, to this node
// itself, and to every Privileged node of this node's swarm. A contract chain
// reaches it.
//
// why Privileged: SeeObjects is in the Privileged and Trusted rows of the
// authorizers matrix (operator, 2026-12-01).
// why a chain reaches the Privileged clause: a Privileged node heads an app's
// contract chain for the rights of its matrix row (operator, 2026-12-08). The
// Trusted clause answers for the Trusted node alone.
// note: AuthorizeTrustedSeeObjects admits a Trusted node acting as itself. No
// other handler in this module grants SeeObjects.
// note: the user's key and words are ordinary objects on a software-key node
// (op_bootstrap.go), so a Privileged node reads them, and so does every
// identity a Privileged node signs mod.auth.see_objects_action to. The
// exposure is known (operator, 2026-12-08).
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *auth.SeeObjectsAction) bool {
	return mod.authorizeUserNodeOrPrivileged(ctx, a.Actor())
}
