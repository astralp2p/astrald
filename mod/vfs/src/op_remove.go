package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRemoveArgs struct {
	In        string
	Out       string
	VFS       *astral.Identity
	Name      *string // the VFS name; nil names vfsapi.DefaultName
	Path      string  `query:"required"`
	Recursive bool
}

// OpRemove removes an entry and answers ack. A folder with entries needs recursive. The content of a removed file
// stays in the repository, unheld, until purge. See VFS 6, section 7.
func (mod *Module) OpRemove(ctx *astral.Context, q *routing.IncomingQuery, args opRemoveArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.openArg(q.Caller(), args.VFS, args.Name).Remove(ctx, args.Path, args.Recursive); err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(&astral.Ack{})
}
