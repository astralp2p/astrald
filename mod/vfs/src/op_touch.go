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
	Name *string // the VFS name; nil names vfsapi.DefaultName
	Path string  `query:"required"`
	Time *astral.Time
}

// OpTouch sets the modification time of a file or a folder and answers the touched entry. The time defaults to the
// node's time. Nothing is created. See VFS 6, section 7.
func (mod *Module) OpTouch(ctx *astral.Context, q *routing.IncomingQuery, args opTouchArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	modTime := time.Now()
	if args.Time != nil {
		modTime = args.Time.Time()
	}

	entry, err := mod.openArg(q.Caller(), args.VFS, args.Name).Touch(ctx, args.Path, modTime)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entry)
}
