package messaging

import (
	"errors"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"gorm.io/gorm"
)

type opMailboxArgs struct {
	Identity string `query:"required"`
	Out      string
}

// OpMailbox answers one participant's record without its access token.
// Identity takes an identity or an alias. A participant is any identity the
// hosting index names, served or not.
//
// why the caller is authorized as well as the origin refused: apphost's endpoints stamp no origin, and a participant's token authenticates there.
func (mod *Module) OpMailbox(ctx *astral.Context, q *routing.IncomingQuery, args opMailboxArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if refusesOrigin(q) {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	// note: the action names the identity, so the name resolves first and its error answers only an authorized caller.
	identity, err := mod.Dir.ResolveIdentity(args.Identity)
	if !mod.Auth.Authorize(ctx, &messaging.SeeMailboxAction{Check: auth.NewCheck(q.Caller()), MailboxID: identity}) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if err != nil {
		return ch.Send(astral.NewError("unknown identity"))
	}

	row, err := mod.db.FindMailbox(identity)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ch.Send(astral.NewError("identity not found"))
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// note: an identity without an alias answers the empty one.
	alias, _ := mod.Dir.GetAlias(row.Identity)

	return ch.Send(&messaging.MailboxInfo{
		Identity: row.Identity,
		Alias:    astral.String8(alias),
	})
}
