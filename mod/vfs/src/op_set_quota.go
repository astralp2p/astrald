package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opSetQuotaArgs struct {
	In     string
	Out    string
	VFS    *astral.Identity `query:"required"`
	Name   *string          // the VFS name; nil names vfsapi.DefaultName
	Bytes  uint64
	Inodes uint64
}

// OpSetQuota sets the byte limit and the inode limit of one named VFS and answers ack. A limit of 0 means no limit.
//
// A limit below the current usage is accepted. It refuses further growth and removes nothing.
func (mod *Module) OpSetQuota(ctx *astral.Context, q *routing.IncomingQuery, args opSetQuotaArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: a caller off a link has no standing to administer this node's VFSes.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	name := argName(args.Name)
	if !mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, name)) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if err := mod.setLimits(args.VFS, name, args.Bytes, args.Inodes); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
