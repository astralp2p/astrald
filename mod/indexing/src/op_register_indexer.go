package indexing

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRegisterIndexerArgs struct {
	Name string `query:"required"`
	In   string
	Out  string
}

// OpRegisterIndexer registers the caller as the owner of a named indexer and
// returns its nonce. Refuses network-origin callers and the node.
func (mod *Module) OpRegisterIndexer(ctx *astral.Context, q *routing.IncomingQuery, args opRegisterIndexerArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: indexing state is this node's own.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(ctx, &indexing.RegisterIndexerAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	if q.Caller().IsEqual(mod.node.Identity()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	nonce, err := mod.RegisterIndexer(ctx, q.Caller(), args.Name)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&nonce)
}
