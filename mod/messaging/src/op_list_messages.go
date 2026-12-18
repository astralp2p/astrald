package messaging

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opListMessagesArgs struct {
	List           string
	From           string
	To             string
	Since          uint64
	UnreadOnly     bool
	AwaitingPickup bool
	Mailbox        string
	Before         uint64
	Limit          uint64
	Out            string
}

// OpListMessages streams one list of a mailbox as envelopes, without bodies,
// and ends the stream with eos. The mailbox is the caller's own, or the one
// Mailbox names as a delegated read.
func (mod *Module) OpListMessages(ctx *astral.Context, q *routing.IncomingQuery, args opListMessagesArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if refusesOrigin(q) {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	caller := q.Caller()
	mailbox := caller
	if args.Mailbox != "" {
		var err error
		if mailbox, err = mod.Dir.ResolveIdentity(args.Mailbox); err != nil {
			// why a name that resolves to nobody is refused and not answered an error: the refusal of a delegated read carries no bytes.
			return ch.Send(auth.ErrNotPermitted)
		}
	}

	own := mailbox.IsEqual(caller)
	if own && (!mod.hosts(caller) || !mod.Auth.Authorize(ctx, &messaging.HostedMailboxRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(caller)}})) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if !own && !mod.admitsReader(ctx, caller, mailbox) {
		return ch.Send(auth.ErrNotPermitted)
	}

	// why listMailbox and not ListMessages: the mailbox is resolved and
	// admitted above, and ListMessages lists through listMailbox as well, so a
	// tool and this operation share one hosting check.
	list, err := mod.listMailbox(mailbox, messaging.ListMessagesRequest{
		List:           args.List,
		From:           args.From,
		To:             args.To,
		Since:          args.Since,
		UnreadOnly:     args.UnreadOnly,
		AwaitingPickup: args.AwaitingPickup,
		Before:         args.Before,
		Limit:          args.Limit,
	})
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	for _, m := range list {
		if err = ch.Send(m); err != nil {
			return err
		}
	}

	return ch.Send(&astral.EOS{})
}
