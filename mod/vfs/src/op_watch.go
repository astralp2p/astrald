package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opWatchArgs struct {
	In   string
	Out  string
	VFS  *astral.Identity
	Name *string // the VFS name; nil names vfsapi.DefaultName
	Path string  // the path the opening asks to read; empty asks for the whole VFS
}

// OpWatch opens a two-way stream that reports the changes of a VFS, as inotify does. It answers ack, then takes
// mod.vfs.add_watch and mod.vfs.rm_watch requests and sends their answers and mod.vfs.watch_event objects until the
// caller closes the channel. A refused request leaves the stream open.
func (mod *Module) OpWatch(ctx *astral.Context, q *routing.IncomingQuery, args opWatchArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	s, err := mod.openArg(q.Caller(), args.VFS, args.Name).openWatchStream(ctx, args.Path)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	defer s.close()

	if err = ch.SendTimeout(&astral.Ack{}, mod.config.WatchSendTimeout); err != nil {
		return err
	}

	ctx, cancel := ctx.WithCancel()
	defer cancel()

	go s.sendLoop(ctx, ch)

	// note: each handler queues one answer. An error it returns ends the query.
	return ch.Switch(
		func(req *vfsapi.AddWatch) error { return s.handleAddWatch(ctx, req) },
		func(req *vfsapi.RmWatch) error { return s.handleRemoveWatch(req) },
		func(obj astral.Object) error { return s.handleUnexpected(obj) },
		channel.WithContext(ctx),
	)
}
