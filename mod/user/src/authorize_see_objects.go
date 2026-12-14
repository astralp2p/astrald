package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeSeeObjects grants object reads to the user identity, to this node
// itself, and to every ManageUserDataAction holder of this node's swarm. A
// contract chain reaches it.
//
// why ManageUserDataAction: it grants object reads only, what a Trusted node
// read before (c9_userdata, operator 2026-12-14). A ManageSwarmAction holder
// reads objects only when it also holds ManageUserDataAction.
// why a chain reaches the holder clause: it replaces the NodeLocal Trusted
// clause, and the handler of a concrete action allows an actor that holds the
// management contract, as every other holder clause does (operator,
// 2026-12-14). A ManageUserDataAction holder now heads an app's contract chain
// for object reads, which a Trusted node could not.
// note: it grants no vfs.ReadAction. Browsing a VFS is ManageSwarmAction's
// (AuthorizeVFSRead).
// note: the user's key and words are ordinary objects on a software-key node
// (op_bootstrap.go), so a ManageUserDataAction holder reads them, and so does
// every identity a holder signs mod.auth.see_objects_action to. The exposure
// is known (operator, 2026-12-08).
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *auth.SeeObjectsAction) bool {
	actor := a.Actor()
	return mod.authorizeUserOrNode(actor) || mod.Holds(actor, manageUserDataAction)
}
