package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// nodeEvaluator returns the evaluator endpoint of the node's own VFS: the node's vfs.authorize.
func (mod *Module) nodeEvaluator() string {
	return evaluatorPrefix + mod.identity.String() + evaluatorSuffix
}

type opAuthorizeArgs struct {
	In  string
	Out string
}

// OpAuthorize is the evaluator of the node's own VFS. It reads one mod.vfs.read_action and answers ack when
// allowsNodeVFSRead allows it; any other action or path answers vfsapi.ErrNotPermitted. A caller other than the node
// is rejected.
//
// why: it asks no named action because only the node may call it; the node asks the evaluator of its VFS as itself
// (askEvaluator), and no other caller has a question to put.
func (mod *Module) OpAuthorize(ctx *astral.Context, q *routing.IncomingQuery, args opAuthorizeArgs) error {
	if !q.Caller().IsEqual(mod.identity) {
		return q.Reject()
	}

	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	var a *vfsapi.ReadAction
	err := ch.Switch(channel.Expect(&a), channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil || !mod.allowsNodeVFSRead(ctx, a) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	return ch.Send(&astral.Ack{})
}

// allowsNodeVFSRead reports whether the user module allows the actor of a to read the path a names in the node's
// VFS. It passes the user module the ObjectID of the file at that path, or nil when the path names no file.
//
// why the user module: it owns /swarmstate and the rules of who sees an entry; a node without it allows nothing.
func (mod *Module) allowsNodeVFSRead(ctx *astral.Context, a *vfsapi.ReadAction) bool {
	if mod.User == nil || !a.VFSID.IsEqual(mod.identity) {
		return false
	}

	names, err := parsePath(string(a.Path))
	if err != nil {
		return false
	}

	vol, err := mod.db.findVolume(mod.identity)
	if err != nil {
		return false
	}

	var fileID *astral.ObjectID
	if id, err := mod.findFileID(vol, names); err == nil {
		fileID = &id
	}

	return mod.User.AuthorizeSwarmStateRead(ctx, a.Actor(), string(a.Path), fileID)
}
