package vfs

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opTouchArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity
	Path string `query:"required"`
}

// OpTouch sets the modification time of a file or a folder to the node's time and answers the touched entry.
// Nothing is created. See VFS 6, section 7.
func (mod *Module) OpTouch(ctx *astral.Context, q *routing.IncomingQuery, args opTouchArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	entry, err := mod.Open(q.Caller(), args.VFS).Chtimes(ctx, args.Path, time.Now())
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entry)
}
