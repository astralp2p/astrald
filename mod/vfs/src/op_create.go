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
// an identity that holds as many VFSes as its VFS limit no vfses left. An identity that may create its own VFSes
// (isHosted) names its own from any origin; any other call needs ManageAction and a local caller.
func (mod *Module) OpCreate(ctx *astral.Context, q *routing.IncomingQuery, args opCreateArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	name := argName(args.Name)
	own := q.Caller().IsEqual(args.VFS) && mod.isHosted(ctx, q.Caller())

	// why the origin: a caller off a link has no standing to administer this node's VFSes.
	if !own && (q.Origin() == astral.OriginNetwork || !mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, name))) {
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
