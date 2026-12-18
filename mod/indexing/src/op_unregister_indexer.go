package indexing

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opUnregisterIndexerArgs struct {
	Nonce astral.Nonce `query:"required"`
	In    string
	Out   string
}

// OpUnregisterIndexer deletes a registration the caller owns, or another's
// registration when the caller may manage indexing.
func (mod *Module) OpUnregisterIndexer(ctx *astral.Context, q *routing.IncomingQuery, args opUnregisterIndexerArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: indexing state is this node's own.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	idxer, err := mod.findIndexerByNonce(ctx, args.Nonce)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	if idxer == nil {
		return ch.Send(astral.Err(indexing.ErrIndexNotFound))
	}

	// why: a registration the caller may not delete answers as a missing one, so a caller cannot probe nonces.
	if !idxer.ownedBy(q.Caller()) && !mod.Auth.Authorize(ctx, &indexing.ManageIndexingAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(astral.Err(indexing.ErrIndexNotFound))
	}

	err = mod.UnregisterIndexer(ctx, args.Nonce)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
