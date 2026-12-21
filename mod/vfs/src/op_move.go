package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opMoveArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity
	Name *string // the VFS name; nil names vfsapi.DefaultName
	From string  `query:"required"`
	To   string  `query:"required"`
}

// OpMove moves or renames an entry and answers the moved entry. Missing parents of the target are created, the
// entry keeps its time, and both parent folders get the node's time. See VFS 6, section 7.
func (mod *Module) OpMove(ctx *astral.Context, q *routing.IncomingQuery, args opMoveArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	entry, err := mod.openArg(q.Caller(), args.VFS, args.Name).Move(ctx, args.From, args.To)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entry)
}
