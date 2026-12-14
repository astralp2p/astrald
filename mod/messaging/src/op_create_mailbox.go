package messaging

import (
	"github.com/astralp2p/astral-go/api/auth"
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

// OpCreateMailbox mints a new participant: a fresh identity with the signed
// hosted_app contract this node issues it, an optional alias and an access
// token, with a mailbox this node hosts under the hosting contract it issues
// the identity.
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

	// why AdminManageApps, as for apphost's token ops: a participant's
	// credential is an apphost access token, so administering participants is
	// administering tokens.
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &auth.AdminManageAppsAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	cred, err := mod.CreateMailbox(ctx, args.Alias, args.Duration)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(cred)
}
