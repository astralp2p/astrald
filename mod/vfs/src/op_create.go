package vfs

import (
	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opCreateArgs struct {
	In  string
	Out string
	VFS *astral.Identity `query:"required"`
}

// OpCreate creates the VFS of an identity with the default quotas and answers ack. A VFS that exists is left
// as it is. The zero identity answers not permitted.
func (mod *Module) OpCreate(ctx *astral.Context, q *routing.IncomingQuery, args opCreateArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: a caller off a link has no standing to administer this node's VFSes.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if !mod.Auth.Authorize(ctx, &vfsapi.ManageAction{Action: auth.NewAction(q.Caller()), VFSID: args.VFS}) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if err := mod.CreateVFS(args.VFS); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
