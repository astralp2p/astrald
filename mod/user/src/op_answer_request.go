package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAnswerRequestArgs struct {
	ID     *astral.ObjectID `query:"required"`
	Answer string           `query:"required"`
	In     string
	Out    string
}

// OpAnswerRequest answers the request with the entry ID id for the caller:
// answer approve approves it and answer decline declines it. It adds the
// entries AnswerAs returns to SwarmState, then answers the first, the answer.
// A refusal of AnswerAs writes nothing.
//
// why no network origin: a decline asks no action, so a remote caller could
// otherwise make this node sign a Decline of any request.
// why a decline asks no action: a Decline grants nothing, and auth checks an
// Approval when a node reads it.
//
// Design: https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) OpAnswerRequest(ctx *astral.Context, q *routing.IncomingQuery, args opAnswerRequestArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	var approve bool
	switch args.Answer {
	case "approve":
		approve = true
	case "decline":
	default:
		return ch.Send(astral.Err(usermod.ErrInvalidAnswer))
	}

	entries, err := mod.AnswerAs(ctx, q.Caller(), args.ID, approve)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	for _, e := range entries {
		if _, err := mod.swarmState.Add(ctx, e); err != nil {
			return ch.Send(astral.Err(err))
		}
	}
	return ch.Send(entries[0])
}
