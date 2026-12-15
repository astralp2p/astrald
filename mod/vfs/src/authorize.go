package vfs

import (
	apiauth "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
)

// access is what an operation asks of a VFS.
type access int

const (
	accessRead access = iota
	accessWrite
)

// isRootCaller reports whether a caller needs no permit: the node's user, and the node. On a node without a user,
// or whose user identity is zero, the node is the only root caller.
func (mod *Module) isRootCaller(caller *astral.Identity) bool {
	if caller.IsZero() {
		return false
	}

	if caller.IsEqual(mod.identity) {
		return true
	}

	return mod.User != nil && caller.IsEqual(mod.User.Identity())
}

// authorizeVFS checks the caller in the order of VFS 6, section 6: authorization first, then whether the VFS
// exists. The caller of this function checks the paths after it.
//
// A read or a write is allowed when the caller is the VFS identity, or a root caller, or holds a permit for the
// action with the VFS in its constraints. A write does not imply a read. The zero identity is never allowed.
// The errors are vfsapi.ErrNotPermitted and vfsapi.ErrNoSuchVFS.
//
// One action is asked per path, and every path must be allowed. No path asks one action with an empty path: an
// action on the whole VFS (vfs.statfs).
// note: a path is asked as the query names it; the op parses it after this call.
func (mod *Module) authorizeVFS(ctx *astral.Context, caller, vfsID *astral.Identity, want access, paths ...string) (*dbVolume, error) {
	if len(paths) == 0 {
		paths = []string{""}
	}

	for _, path := range paths {
		if !mod.mayAccess(ctx, caller, vfsID, want, path) {
			return nil, vfsapi.ErrNotPermitted
		}
	}

	return mod.db.findVolume(vfsID)
}

// mayAccess reports whether a caller may read or write a path of a VFS: the caller is the VFS identity, or a root
// caller, or holds a permit for the action with the VFS in its constraints. The zero identity may do nothing.
//
// note: the action carries the path, so a handler may decide by it; the constraints of a permit do not read it.
func (mod *Module) mayAccess(ctx *astral.Context, caller, vfsID *astral.Identity, want access, path string) bool {
	switch {
	case caller.IsZero():
		return false
	case caller.IsEqual(vfsID), mod.isRootCaller(caller):
		return true
	}

	action := apiauth.NewAction(caller)

	switch want {
	case accessRead:
		return mod.Auth.Authorize(ctx, &vfsapi.ReadAction{Action: action, VFSID: vfsID, Path: astral.String16(path)})
	case accessWrite:
		return mod.Auth.Authorize(ctx, &vfsapi.WriteAction{Action: action, VFSID: vfsID, Path: astral.String16(path)})
	}

	return false
}

// authorizeManage checks the caller for an administration operation: a root caller, or a holder of a permit for
// the manage action. It returns vfsapi.ErrNotPermitted.
//
// note: a manage operation also refuses a query from the network; the operation checks the origin.
func (mod *Module) authorizeManage(ctx *astral.Context, caller *astral.Identity) error {
	switch {
	case caller.IsZero():
	case mod.isRootCaller(caller):
		return nil
	case mod.Auth.Authorize(ctx, &vfsapi.ManageAction{Action: apiauth.NewAction(caller)}):
		return nil
	}

	return vfsapi.ErrNotPermitted
}

// authorizeVFSQuery authorizes the caller of a query on the VFS the query names, once per path the query names, and
// returns the VFS. A nil vfsArg names the caller. No path asks one action with an empty path (authorizeVFS).
//
// The caller checks the paths after this call, as VFS 6, section 6 orders it.
func (mod *Module) authorizeVFSQuery(ctx *astral.Context, q *routing.IncomingQuery, vfsArg *astral.Identity, want access, paths ...string) (*dbVolume, error) {
	if vfsArg == nil {
		vfsArg = q.Caller()
	}

	return mod.authorizeVFS(ctx, q.Caller(), vfsArg, want, paths...)
}

// authorizeManageQuery checks a query for a manage operation: it must not come from the network, and its caller
// must be a root caller or hold a permit for the manage action. It returns vfsapi.ErrNotPermitted.
//
// why: a manage operation administers every VFS of the node, so a caller off a link has no standing to run it,
// as with the other administration operations of astrald.
func (mod *Module) authorizeManageQuery(ctx *astral.Context, q *routing.IncomingQuery) error {
	if q.Origin() == astral.OriginNetwork {
		return vfsapi.ErrNotPermitted
	}

	return mod.authorizeManage(ctx, q.Caller())
}

// authorizeEvaluatorQuery checks a query that names the evaluator of a VFS: it must not come from the network, and
// its caller must be the VFS identity, a root caller, or hold a permit for the manage action. It returns
// vfsapi.ErrNotPermitted.
//
// why: the field decides who reads and writes the VFS, so it is set by whoever may set a permit for it, and by
// an administrator (operator decision, 2026-11-13).
func (mod *Module) authorizeEvaluatorQuery(ctx *astral.Context, q *routing.IncomingQuery, vfsID *astral.Identity) error {
	caller := q.Caller()
	if q.Origin() != astral.OriginNetwork && !caller.IsZero() && caller.IsEqual(vfsID) {
		return nil
	}

	return mod.authorizeManageQuery(ctx, q)
}
