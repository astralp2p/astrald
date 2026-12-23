package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opStatArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity
	Name *string // the VFS name; nil names vfsapi.DefaultName
	Path string  `query:"required"`
}

// OpStat answers the entry at a path (VFS 6, section 7). For "/" the entry has an empty Name, the folder flag,
// the root ObjectID and the root's modification time.
func (mod *Module) OpStat(ctx *astral.Context, q *routing.IncomingQuery, args opStatArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	entry, err := mod.openArg(q.Caller(), args.VFS, args.Name).Stat(ctx, args.Path)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entry)
}
