package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeVFSRead grants reading every VFS of this node to every Privileged
// node of this node's swarm. A contract chain reaches it. mod/vfs grants the
// VFS identity, the user and this node.
//
// why Privileged only: VFS read is in the Privileged row of the authorizers
// matrix alone (operator, 2026-12-08). A Trusted node reads file contents by
// ObjectID through SeeObjects, and not their names.
// why a chain reaches it: a Privileged node heads an app's contract chain for
// the rights of its matrix row (operator, 2026-12-08).
// why in mod/user: the power is read here (the walk), as mod/sys keeps the
// manager's read clause.
// note: the vfs module registers its own read handler concurrently, so that
// handler may ask the VFS's evaluator about a Privileged node before this one
// runs.
// note: a zero or nil VFSID names no VFS, and is refused (mod/vfs isOwnerOrRoot).
func (mod *Module) AuthorizeVFSRead(ctx *astral.Context, a *vfsapi.ReadAction) bool {
	return !a.VFSID.IsZero() && mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(a.Actor())})
}

// AuthorizeVFSWrite grants changing every VFS of this node to every Privileged
// node of this node's swarm. A contract chain reaches it. mod/vfs grants the
// VFS identity, the user and this node.
//
// why Privileged only: VFS write is in the Privileged row of the authorizers
// matrix alone (operator, 2026-12-01).
// why a chain reaches it: a Privileged node heads an app's contract chain for
// the rights of its matrix row (operator, 2026-12-08).
// note: every VFS includes this node's own, whose /swarmstate folder holds the
// SwarmState files (swarmstate_files.go).
// note: vfs.write stores content in the local repository, which the indexers
// follow, so a Privileged node stores objects here without StoreObjects.
// note: a zero or nil VFSID names no VFS, and is refused (mod/vfs isOwnerOrRoot).
func (mod *Module) AuthorizeVFSWrite(ctx *astral.Context, a *vfsapi.WriteAction) bool {
	return !a.VFSID.IsZero() && mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(a.Actor())})
}
