package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizePrivilegedSeeNodeState grants reads of this node's state to a
// Privileged sibling. A contract chain reaches it.
//
// note: the state includes the log stream, which records every caller's
// activity on this node, and the tree path /mod/auth/authorizers, whose
// assignments carry the bearer token this node presents to an external
// authorizer.
func (mod *Module) AuthorizePrivilegedSeeNodeState(ctx *astral.Context, a *auth.SeeNodeStateAction) bool {
	return mod.isPrivilegedSibling(a.Actor())
}

// AuthorizePrivilegedUseBlueprints grants reading and registering this node's
// blueprints to a Privileged sibling. A contract chain reaches it.
//
// note: a registered name stays taken until a restart; a native type is
// already registered and refuses a second registration.
func (mod *Module) AuthorizePrivilegedUseBlueprints(ctx *astral.Context, a *auth.UseBlueprintsAction) bool {
	return mod.isPrivilegedSibling(a.Actor())
}

// AuthorizePrivilegedVFSRead grants reads of any VFS on this node to a
// Privileged sibling. A contract chain reaches it.
//
// why any VFS: the matrix grants every VFS of the sibling, app VFSes included.
// note: no Privileged clause answers vfsapi.ManageAction, and vfs.volumes, a
// manage op, refuses a network origin, so a Privileged sibling reads only a
// VFS it names.
func (mod *Module) AuthorizePrivilegedVFSRead(ctx *astral.Context, a *vfsapi.ReadAction) bool {
	return !a.VFSID.IsZero() && mod.isPrivilegedSibling(a.Actor())
}

// AuthorizePrivilegedVFSWrite grants changes to any VFS on this node to a
// Privileged sibling. A contract chain reaches it.
//
// note: a VFS stores the content it is given in the default repository, which
// the auth and crypto indexers follow.
func (mod *Module) AuthorizePrivilegedVFSWrite(ctx *astral.Context, a *vfsapi.WriteAction) bool {
	return !a.VFSID.IsZero() && mod.isPrivilegedSibling(a.Actor())
}

// isPrivilegedSibling reports whether actor is a Privileged member other than
// this node.
//
// why this node is refused, though it is Privileged on a claimed node: its own
// rights come from the user-or-node rules and the vfs root caller rule, so a
// Privileged clause answers for siblings only.
func (mod *Module) isPrivilegedSibling(actor *astral.Identity) bool {
	if actor.IsZero() || actor.IsEqual(mod.node.Identity()) {
		return false
	}
	return mod.isPrivileged(actor)
}
