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
	Endpoint string
}

// OpSetEvaluator names the evaluator of an identity, which answers for all its VFSes, and answers ack. An empty
// endpoint clears it. The op takes no name, and the identity needs no VFS. An endpoint that is not
// astral://<identity-or-alias>:<op> answers invalid endpoint. The identity names vfs.authorize, or any op on itself;
// a caller that may manage the identity names any op. The zero identity answers not permitted.
func (mod *Module) OpSetEvaluator(ctx *astral.Context, q *routing.IncomingQuery, args opSetEvaluatorArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: the field decides who may read and write the VFS, so a caller off a link may not set it.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	admin := mod.Auth.Authorize(ctx, manageActionOf(q.Caller(), args.VFS, ""))
	if !admin && (q.Caller().IsZero() || !q.Caller().IsEqual(args.VFS)) {
		return ch.Send(astral.Err(vfsapi.ErrNotPermitted))
	}

	if err := mod.setEvaluator(args.VFS, args.Endpoint, admin); err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
