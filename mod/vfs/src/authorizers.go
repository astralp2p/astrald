package vfs

import (
	"slices"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*vfsapi.ReadAction](ownsRead),
		authmod.Func[*vfsapi.ReadAction](mod.isNode),
		authmod.Func[*vfsapi.WriteAction](ownsWrite),
		authmod.Func[*vfsapi.WriteAction](mod.isNode),
		authmod.Func[*vfsapi.ManageAction](mod.isNode),
		authmod.NodeLocal(authmod.Func[*objectsapi.ReadObjectAction](mod.holdsRead)),
		authmod.NodeLocal(authmod.Func[*objectsapi.SearchObjectAction](mod.holdsSearch)),
	}
}

func ownsRead(_ *astral.Context, a *vfsapi.ReadAction) bool {
	return !a.VFSID.IsZero() && a.Actor().IsEqual(a.VFSID)
}

func ownsWrite(_ *astral.Context, a *vfsapi.WriteAction) bool {
	return !a.VFSID.IsZero() && a.Actor().IsEqual(a.VFSID)
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.identity)
}

func (mod *Module) holdsRead(_ *astral.Context, a *objectsapi.ReadObjectAction) bool {
	return mod.holds(a.Actor(), a.ObjectID)
}

func (mod *Module) holdsSearch(_ *astral.Context, a *objectsapi.SearchObjectAction) bool {
	return mod.holds(a.Actor(), a.ObjectID)
}

// holds reports whether the VFS of actor has a file, or a folder whose current directory has, the complete ObjectID.
func (mod *Module) holds(actor *astral.Identity, id *astral.ObjectID) bool {
	if id.IsPartial() {
		return false
	}

	vfsIDs, err := mod.db.findVFSesWithObject(id)
	if err != nil {
		mod.log.Log("find the VFSes of %v: %v", id, err)
		return false
	}

	return slices.ContainsFunc(vfsIDs, actor.IsEqual)
}
