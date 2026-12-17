package messaging

import (
	"errors"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opReadMessagesArgs struct {
	Peek bool
	In   string
	Out  string
}

// errReadRefused is what readFor answers for a delegated reader the read
// refuses: the operation then ends the query with no answer.
var errReadRefused = errors.New("read refused")

// OpReadMessages reads whole messages from a mailbox, with their direct
// replies: the caller's own, or the one the request's Mailbox names as a
// delegated read. The request arrives after the query is accepted, as one
// messaging.read_messages_request.
//
// why a refused delegated read ends the query with no answer: the request names the mailbox, and a refusal carries no bytes.
//
// why a caller whose own mailbox is not hosted is answered errNotParticipant: it tells that apart from a node that went silent.
func (mod *Module) OpReadMessages(ctx *astral.Context, q *routing.IncomingQuery, args opReadMessagesArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if refusesOrigin(q) {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}
	if !mod.mayRead(q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	var req *messaging.ReadMessagesRequest
	if err := ch.Switch(channel.Expect(&req)); err != nil {
		return ch.Send(astral.Err(err))
	}

	res, err := mod.readFor(ctx, q.Caller(), req, args.Peek)
	switch {
	case errors.Is(err, errReadRefused):
		return nil
	case err != nil:
		return ch.Send(astral.Err(err))
	}

	return ch.Send(res)
}

// readFor answers the read the caller asked for: its own mailbox, answered
// errNotParticipant where this node does not host it, or a delegated read of
// another, answered errReadRefused where admitsReader refuses it.
func (mod *Module) readFor(ctx *astral.Context, caller *astral.Identity, req *messaging.ReadMessagesRequest, peek bool) (*messaging.ReadMessagesResult, error) {
	mailbox := mailboxOf(req)

	if mailbox == nil || mailbox.IsEqual(caller) {
		if !mod.holdsMailbox(ctx, caller) {
			return nil, errNotParticipant
		}
		if peek {
			return mod.peek(caller, req)
		}
		return mod.ReadMessages(ctx, caller, req)
	}

	if !mod.admitsReader(ctx, caller, mailbox) {
		return nil, errReadRefused
	}
	return mod.read(mailbox, req, true)
}
