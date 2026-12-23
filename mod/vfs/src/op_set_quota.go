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
	Bytes  *uint64          // the byte limit; nil leaves it as it is
	Inodes *uint64          // the inode limit; nil leaves it as it is
	VFSes  *uint64          `query:"key:vfses"` // the VFS limit; nil leaves it as it is
}

// OpSetQuota sets the limits of an identity, which cover all its VFSes together: the byte limit, the inode limit and
// the VFS limit. It answers ack. An omitted limit stays as it is, so a limit never set keeps following the config.
// A limit of 0 means no limit. The op takes no name, and the identity needs no VFS. The zero identity answers not
// permitted.
//
// A limit below the current usage or count is accepted. It refuses growth and new VFSes, and removes nothing.
//
// why the key of VFSes: the default key of the field would be vf_ses.
func (mod *Module) OpSetQuota(ctx *astral.Context, q *routing.IncomingQuery, args opSetQuotaArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: a caller off a link has no standing to administer this node's VFSes.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if !mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, "")) || args.VFS.IsZero() {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	update := limitUpdate{Bytes: args.Bytes, Inodes: args.Inodes, VFSes: args.VFSes}
	if err := mod.db.setIdentityLimits(args.VFS, update); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
