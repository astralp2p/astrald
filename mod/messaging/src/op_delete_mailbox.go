package messaging

import (
	"errors"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/messaging"
)

type opDeleteMailboxArgs struct {
	Identity string `query:"required"`
	Out      string
}

// OpDeleteMailbox removes a participant: revokes every token and grant its
// identity holds, unsets its alias and withdraws its mailbox from this node with
// the mail it owns. The hosting contract is not revoked. Identity takes an
// identity or an alias.
func (mod *Module) OpDeleteMailbox(ctx *astral.Context, q *routing.IncomingQuery, args opDeleteMailboxArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if refusesOrigin(q) {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	// why AdminManageApps, as for apphost's token ops: a participant's
	// credential is an apphost access token, so administering participants is
	// administering tokens.
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &authapi.AdminManageAppsAction{Action: authapi.NewAction(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	identity, err := mod.Dir.ResolveIdentity(args.Identity)
	if err != nil {
		return ch.Send(astral.NewError("unknown identity"))
	}

	err = mod.DeleteMailbox(ctx, identity)
	if errors.Is(err, messaging.ErrIdentityNotFound) {
		return ch.Send(astral.NewError("identity not found"))
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
