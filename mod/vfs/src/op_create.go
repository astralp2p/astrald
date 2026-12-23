package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opCreateArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity `query:"required"`
	Name *string          // the VFS name; nil names vfsapi.DefaultName
}

// OpCreate creates the VFS of an identity named name and answers ack. A VFS that exists is left as it is and
// answers ack. The zero identity answers not permitted, a name that breaks the rules invalid name, and a new VFS of
// an identity that holds as many VFSes as its VFS limit no vfses left.
func (mod *Module) OpCreate(ctx *astral.Context, q *routing.IncomingQuery, args opCreateArgs) error {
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

	// why before CreateVFS: CreateVFS takes an empty name for the default, and an op that sends one is refused.
	if err := vfsapi.ValidateVFSName(name); err != nil {
		return ch.Send(astral.Err(err))
	}

	if err := mod.CreateVFS(args.VFS, name); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
