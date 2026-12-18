package messaging

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opCreateMailboxArgs struct {
	Alias    string
	Duration astral.Duration
	Out      string
}

// OpCreateMailbox mints a participant with a mailbox this node hosts
// (CreateMailbox).
//
// The participant it mints takes mail from nobody until something permits it.
// The node holds no reachability of its own, so a participant is reachable
// where a handler, a contract or an external authority says so.
func (mod *Module) OpCreateMailbox(ctx *astral.Context, q *routing.IncomingQuery, args opCreateMailboxArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if refusesOrigin(q) {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &messaging.ManageMailboxAction{Check: authapi.NewCheck(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	cred, err := mod.CreateMailbox(ctx, args.Alias, args.Duration)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(cred)
}
