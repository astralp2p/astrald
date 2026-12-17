package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAnswerRequestArgs struct {
	ID     *astral.ObjectID `query:"required"`
	Answer string           `query:"required"`
	As     string
	In     string
	Out    string
}

// OpAnswerRequest answers the request with the entry ID id as the node or the
// user: answer approve approves it and answer decline declines it, and as is
// "node" (the default) or "user". It adds the entries AnswerAs returns to
// SwarmState, then answers the first, the answer. A refusal of AnswerAs
// writes nothing.
//
// why AnswerRequestAction: it admits who may call, the node, the swarm user
// and the appointed manager on a local query, and names no signer. The
// signer's power is what AnswerAs checks.
// why the wait first: the caller may be the user, whom the active contract
// names.
// why a decline asks the approve action: this node's Decline ends its
// auto-answer rules (autoAnswer, answerContract), so it vetoes this node's
// approval.
//
// Design: https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) OpAnswerRequest(ctx *astral.Context, q *routing.IncomingQuery, args opAnswerRequestArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &userapi.AnswerRequestAction{Action: authapi.NewAction(q.Caller()), RequestID: args.ID}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	var approve bool
	switch args.Answer {
	case "approve":
		approve = true
	case "decline":
	default:
		return ch.Send(astral.Err(usermod.ErrInvalidAnswer))
	}
	var signer *astral.Identity
	switch args.As {
	case "", "node":
		signer = mod.node.Identity()
	case "user":
		signer = mod.Identity()
	default:
		return ch.Send(astral.Err(usermod.ErrInvalidAs))
	}

	entries, err := mod.answerRequest(ctx, signer, args.ID, approve)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entries[0])
}

// answerRequest answers the request id as signer through AnswerAs and adds
// the entries it returns to SwarmState, in order.
//
// why answerMu: AnswerAs signs when the set holds no earlier answer, so two
// answers that run at once would each miss the other's and sign twice.
// why the lock ends before the reply: a caller that does not read must not
// hold up the next answer.
func (mod *Module) answerRequest(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error) {
	mod.answerMu.Lock()
	defer mod.answerMu.Unlock()

	entries, err := mod.AnswerAs(ctx, signer, id, approve)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if _, err := mod.swarmState.Add(ctx, e); err != nil {
			return nil, err
		}
	}
	return entries, nil
}
