package vfs

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opWriteArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity
	Name *string // the VFS name; nil names vfsapi.DefaultName
	Path string  `query:"required"`
}

// OpWrite creates or replaces a file. It answers ack when the writer is open, receives blobs until a
// mod.objects.commit_msg, commits the content and answers the entry. A stream that ends before the commit message
// changes nothing. Content of zero bytes is an empty file, stored as astral.EmptyID. See VFS 6, sections 7 and 10.
func (mod *Module) OpWrite(ctx *astral.Context, q *routing.IncomingQuery, args opWriteArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	w, err := mod.openArg(q.Caller(), args.VFS, args.Name).Write(ctx, args.Path)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	defer w.Discard()

	if err = ch.Send(&astral.Ack{}); err != nil {
		return err
	}

	entry, err := receiveContent(ctx, ch, w)
	switch {
	case err != nil:
		return ch.Send(astral.Err(err))
	case entry == nil:
		// note: the stream ended before the commit message; nothing changes.
		return nil
	}
	return ch.Send(entry)
}
