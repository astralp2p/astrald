package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opSetIdentityQuotaArgs struct {
	In     string
	Out    string
	VFS    *astral.Identity `query:"required"`
	Bytes  uint64
	Inodes uint64
}

// OpSetIdentityQuota sets the caps of an identity over all its VFSes, the byte cap and the inode cap, and answers
// ack. A cap of 0 means no cap. The identity needs no VFS. The zero identity answers not permitted.
//
// A cap below the current usage is accepted. It refuses further growth and removes nothing.
func (mod *Module) OpSetIdentityQuota(ctx *astral.Context, q *routing.IncomingQuery, args opSetIdentityQuotaArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: a caller off a link has no standing to administer this node's VFSes.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if !mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, "")) || args.VFS.IsZero() {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if err := mod.db.setIdentityLimits(args.VFS, args.Bytes, args.Inodes); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
