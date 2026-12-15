package user

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeVFSRead grants reading every VFS of this node to every
// ManageSwarmAction holder of this node's swarm. A contract chain reaches it.
// mod/vfs grants the VFS identity, the user and this node.
// AuthorizeMemberSwarmStateRead adds every member reading user.SwarmStateDir
// of this node's own VFS as itself.
//
// why ManageSwarmAction holders only: VFS read and write go to
// ManageSwarmAction, not to ManageUserDataAction (c9_userdata, c9_privpowers,
// operator 2026-12-14). A ManageUserDataAction holder reads file contents by
// ObjectID through SeeObjects, and not their names.
// why a chain reaches it: a ManageSwarmAction holder heads an app's contract
// chain for the powers of ManageSwarmAction (operator, 2026-12-08,
// 2026-12-14).
// why in mod/user: the power is read here (Holds), as mod/sys keeps the
// manager's read clause.
// note: the vfs module registers its own read handler concurrently, so that
// handler may ask the VFS's evaluator about a ManageSwarmAction holder before
// this one runs.
// note: a zero or nil VFSID names no VFS, and is refused (mod/vfs isOwnerOrRoot).
func (mod *Module) AuthorizeVFSRead(ctx *astral.Context, a *vfsapi.ReadAction) bool {
	return !a.VFSID.IsZero() && mod.Holds(a.Actor(), manageSwarmAction)
}

// AuthorizeVFSWrite grants changing every VFS of this node to every
// ManageSwarmAction holder of this node's swarm. A contract chain reaches it.
// mod/vfs grants the VFS identity, the user and this node.
//
// why ManageSwarmAction holders only: VFS write was in the Privileged row of
// the authorizers matrix alone (operator, 2026-12-01), and goes to
// ManageSwarmAction (c9_userdata, c9_privpowers, operator 2026-12-14).
// why a chain reaches it: a ManageSwarmAction holder heads an app's contract
// chain for the powers of ManageSwarmAction (operator, 2026-12-08,
// 2026-12-14).
// note: every VFS includes this node's own, whose /swarmstate folder holds the
// SwarmState files (swarmstate_files.go).
// note: vfs.write stores content in the local repository, which the indexers
// follow, so a ManageSwarmAction holder stores objects here without
// StoreObjects.
// note: a zero or nil VFSID names no VFS, and is refused (mod/vfs isOwnerOrRoot).
func (mod *Module) AuthorizeVFSWrite(ctx *astral.Context, a *vfsapi.WriteAction) bool {
	return !a.VFSID.IsZero() && mod.Holds(a.Actor(), manageSwarmAction)
}
