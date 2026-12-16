package vfs

import (
	apiauth "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// addAuthorizers registers the module's handlers with the auth module. See VFS 6, section 6.
//
// why: the handlers of the three vfs actions are not NodeLocal, so a contract signed by a VFS identity or a root
// caller is honoured at every level of a chain once the node has indexed it.
//
// why: the see_objects handler is NodeLocal, so a VFS identity cannot hand "read my files by ObjectID" down a
// contract chain (operator decision, 2026-11-12).
//
// note: mod/user grants read and write to a Privileged node of the swarm, and mod/sys grants read to the
// manager, each in a handler of its own.
func (mod *Module) addAuthorizers() {
	mod.Auth.Add(
		authmod.Func[*vfsapi.ReadAction](mod.AuthorizeReadAction),
		authmod.Func[*vfsapi.WriteAction](mod.AuthorizeWriteAction),
		authmod.Func[*vfsapi.ManageAction](mod.AuthorizeManageAction),
		authmod.NodeLocal(authmod.Func[*apiauth.SeeObjectsAction](mod.AuthorizeSeeObjects)),
	)
}

// AuthorizeReadAction allows the VFS identity to read its own VFS, and a root caller to read any VFS. It never
// asks an evaluator; the op does, after the auth module refuses (mayAccess).
func (mod *Module) AuthorizeReadAction(_ *astral.Context, a *vfsapi.ReadAction) bool {
	return mod.isOwnerOrRoot(a.Actor(), a.VFSID)
}

// AuthorizeWriteAction allows the VFS identity to change its own VFS, and a root caller to change any VFS. It never
// asks an evaluator; the op does, after the auth module refuses (mayAccess).
func (mod *Module) AuthorizeWriteAction(_ *astral.Context, a *vfsapi.WriteAction) bool {
	return mod.isOwnerOrRoot(a.Actor(), a.VFSID)
}

// AuthorizeManageAction allows a root caller to administer VFSes. It never asks an evaluator.
func (mod *Module) AuthorizeManageAction(_ *astral.Context, a *vfsapi.ManageAction) bool {
	return mod.isRootCaller(a.Actor())
}

// isOwnerOrRoot reports whether actor is the non-zero VFS identity or a root caller.
//
// note: the zero identity is never a VFS identity, so a zero VFSID allows no one.
func (mod *Module) isOwnerOrRoot(actor, vfsID *astral.Identity) bool {
	if actor.IsZero() || vfsID.IsZero() {
		return false
	}

	return actor.IsEqual(vfsID) || mod.isRootCaller(actor)
}

// AuthorizeSeeObjects allows reading one object by ObjectID when a file with that ObjectID, or a folder whose
// current directory has it, exists in a VFS the actor may read: the actor is that VFS identity, or allows says yes.
//
// A replaced directory is in no row and is refused.
//
// The action must name one complete ObjectID. A partial ID is refused.
// The Repo field is ignored. A database error refuses. A refusal is the same for an unknown ObjectID and for an
// ObjectID of another VFS.
//
// note: objects.describe and objects.find ask without an ObjectID (VFS 6, section 6), so this handler refuses them.
func (mod *Module) AuthorizeSeeObjects(ctx *astral.Context, a *apiauth.SeeObjectsAction) bool {
	id := a.ObjectID
	if id.IsPartial() {
		return false
	}

	vfsIDs, err := mod.db.findVFSesWithObject(id)
	if err != nil {
		mod.log.Log("find the VFSes of %v: %v", id, err)
		return false
	}

	// why: the owner of any VFS holding the object is allowed without a question, so the evaluator of another VFS
	// holding the same content never delays it.
	for _, vfsID := range vfsIDs {
		if !a.Actor().IsZero() && a.Actor().IsEqual(vfsID) {
			return true
		}
	}

	// note: VFS 6, section 6 "Reading by ObjectID" names no root caller here, so allows is asked alone.
	// note: the read names no path, so an evaluator decides for the whole VFS.
	for _, vfsID := range vfsIDs {
		if !a.Actor().IsZero() && mod.allows(ctx, a.Actor(), vfsID, readAt("")) {
			return true
		}
	}

	return false
}
