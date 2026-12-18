package messaging

import (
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

// OpReadMessages reads whole messages from a mailbox, with their direct
// replies: the caller's own, or the one the request's Mailbox names as a
// delegated read. The request arrives after the query is accepted, as one
// messaging.read_messages_request.
//
// why a refused delegated read ends the query with no answer: the request names the mailbox, and a refusal carries no bytes.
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

	caller := q.Caller()
	mailbox := mailboxOf(req)

	var res *messaging.ReadMessagesResult
	var err error
	switch {
	case mailbox != nil && !mailbox.IsEqual(caller):
		if !mod.admitsReader(ctx, caller, mailbox) {
			return nil
		}
		res, err = mod.read(mailbox, req, true)
	case !mod.hosts(caller) || !mod.Auth.Authorize(ctx, &messaging.HostedMailboxRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(caller)}}):
		err = errNotParticipant
	case args.Peek:
		res, err = mod.peek(caller, req)
	default:
		res, err = mod.ReadMessages(ctx, caller, req)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(res)
}
