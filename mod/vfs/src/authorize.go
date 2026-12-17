package vfs

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// access is a read or a write at path. An empty path is the whole VFS.
type access struct {
	write bool
	path  string
}

func readAt(path string) access  { return access{path: path} }
func writeAt(path string) access { return access{write: true, path: path} }

func (a access) action(caller, vfsID *astral.Identity) auth.ActionObject {
	base := auth.NewAction(caller)
	path := astral.String16(a.path)
	if a.write {
		return &vfsapi.WriteAction{Action: base, VFSID: vfsID, Path: path}
	}
	return &vfsapi.ReadAction{Action: base, VFSID: vfsID, Path: path}
}

// AuthorizeSeeObjects allows reading one object by its complete ObjectID when a VFS the actor may read holds it.
// todo: delete once mod/apphost asks objects.ReadObjectAction.
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *auth.SeeObjectsAction) bool {
	if a.ObjectID.IsPartial() {
		return false
	}

	vfsIDs, err := mod.db.findVFSesWithObject(a.ObjectID)
	if err != nil {
		mod.log.Log("find the VFSes of %v: %v", a.ObjectID, err)
		return false
	}

	// why: the owner is allowed before any evaluator of another VFS holding the same content is asked.
	if slices.ContainsFunc(vfsIDs, a.Actor().IsEqual) {
		return true
	}

	return slices.ContainsFunc(vfsIDs, func(vfsID *astral.Identity) bool {
		return mod.vfsOf(a.Actor(), vfsID).authorize(ctx, readAt(""))
	})
}
