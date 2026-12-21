package vfs

import (
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opSetEvaluatorArgs struct {
	In       string
	Out      string
	VFS      *astral.Identity `query:"required"`
	Name     *string          // the VFS name; nil names vfsapi.DefaultName
	Endpoint string
}

// OpSetEvaluator names the evaluator of one named VFS and answers ack. An empty endpoint clears it. An endpoint that is
// not astral://<identity-or-alias>:<op> answers invalid endpoint. The VFS identity names vfs.authorize, or any op
// on itself; a caller that may manage the VFS names any op.
func (mod *Module) OpSetEvaluator(ctx *astral.Context, q *routing.IncomingQuery, args opSetEvaluatorArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: the field decides who may read and write the VFS, so a caller off a link may not set it.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	name := argName(args.Name)
	admin := mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, name))
	if !admin && (q.Caller().IsZero() || !q.Caller().IsEqual(args.VFS)) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if err := mod.setEvaluator(args.VFS, name, args.Endpoint, admin); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
