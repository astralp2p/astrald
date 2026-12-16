package vfs

import (
	apiauth "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
)

// access is a read or a write at path. An empty path is the whole VFS.
type access struct {
	write bool
	path  string
}

func readAt(path string) access  { return access{path: path} }
func writeAt(path string) access { return access{write: true, path: path} }

func (a access) action(caller, vfsID *astral.Identity) apiauth.ActionObject {
	base := apiauth.NewAction(caller)
	path := astral.String16(a.path)
	if a.write {
		return &vfsapi.WriteAction{Action: base, VFSID: vfsID, Path: path}
	}
	return &vfsapi.ReadAction{Action: base, VFSID: vfsID, Path: path}
}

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

// allows reports whether the auth module allows want for caller, or else the evaluator of the VFS does.
// why: asked here, once about the caller, and never in the auth walk, which would ask it about a contract's issuer.
func (mod *Module) allows(ctx *astral.Context, caller, vfsID *astral.Identity, want access) bool {
	action := want.action(caller, vfsID)

	return mod.Auth.Authorize(ctx, action) || mod.askEvaluator(ctx, action, vfsID)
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
