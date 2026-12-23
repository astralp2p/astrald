package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opAuthorizeArgs struct {
	In  string
	Out string
}

// OpAuthorize evaluates the node's default VFS: it answers ack when the user module allows the read, else not
// permitted. A question about another VFS of the node, or another name, is refused.
// why: only the node calls it, so it asks no named action.
// why the default name only: SwarmState lives in the node's default VFS, and the user module rules only on it.
func (mod *Module) OpAuthorize(ctx *astral.Context, q *routing.IncomingQuery, args opAuthorizeArgs) error {
	if !q.Caller().IsEqual(mod.identity) {
		return q.Reject()
	}

	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	refused := astral.Err(vfsapi.ErrNotPermitted)

	var a *vfsapi.ReadAction
	err := ch.Switch(channel.Expect(&a), channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil || mod.User == nil || !a.VFSID.IsEqual(mod.identity) || a.Name != vfsapi.DefaultName {
		return ch.Send(refused)
	}

	if _, err := parsePath(string(a.Path)); err != nil {
		return ch.Send(refused)
	}

	var fileID *astral.ObjectID
	if e, err := mod.Open(mod.identity, mod.identity, vfsapi.DefaultName).Stat(ctx, string(a.Path)); err == nil && !e.IsFolder() {
		fileID = &e.ID
	}

	if !mod.User.AuthorizeSwarmStateRead(ctx, a.Actor(), string(a.Path), fileID) {
		return ch.Send(refused)
	}
	return ch.Send(&astral.Ack{})
}
