package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAnswerRequestArgs struct {
	ID     *astral.ObjectID `query:"required"`
	Answer string           `query:"required"`
	// As names the key the answer is signed with: node, user, or empty for
	// the kind's own signer (usermod.AnswerSigner).
	As  string
	In  string
	Out string
}

// OpAnswerRequest answers the request with the entry ID id for the caller:
// answer approve approves it and answer decline declines it, signed with the
// key as names (usermod.Module.AnswerAs). It adds the entries AnswerAs
// returns to SwarmState, then answers the first, the answer. A refusal of
// AnswerAs writes nothing.
//
// why no network origin: an answer is signed with the keys this node holds,
// the user key included, so a caller on another node answers through its own.
// why a decline asks the approve action: this node's Decline ends its
// auto-answer rules (autoAnswer, answerContract), so it vetoes this node's
// approval.
// note: the appointed manager holds the answer action of every kind on a
// query from this node (managerAnswer), so it answers here, and asks this
// node for the user key's signature on a join or an expulsion (c7_reversal).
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
	as := usermod.AnswerSigner(args.As)
	if !as.Valid() {
		return ch.Send(astral.Err(usermod.ErrInvalidSigner))
	}
	if err := mod.waitReady(ctx); err != nil {
		return err
	}

	// why the origin mark: the appointed manager answers on a query that
	// originates on this node alone (managerAnswer).
	entries, err := mod.answerRequest(authmod.WithQueryOrigin(ctx, q.Origin()), q.Caller(), args.ID, approve, as)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(entries[0])
}

// answerRequest answers the request id for actor with the key as names
// through AnswerAs, and adds the entries it returns to SwarmState, in order.
//
// why answerMu: AnswerAs signs when the set holds no earlier answer, so two
// answers that run at once would each miss the other's and sign twice.
// why the lock ends before the reply: a caller that does not read must not
// hold up the next answer.
func (mod *Module) answerRequest(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool, as usermod.AnswerSigner) ([]astral.Object, error) {
	mod.answerMu.Lock()
	defer mod.answerMu.Unlock()

	entries, err := mod.AnswerAs(ctx, actor, id, approve, as)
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
