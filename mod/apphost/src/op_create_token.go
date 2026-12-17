package apphost

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opCreateTokenArgs struct {
	Identity string `query:"required"`
	Duration astral.Duration
	Out      string
}

func (mod *Module) OpCreateToken(ctx *astral.Context, q *routing.IncomingQuery, args opCreateTokenArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	identity, err := mod.Dir.ResolveIdentity(args.Identity)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	if identity.IsZero() {
		return ch.Send(astral.NewError("missing identity"))
	}

	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &apphostapi.ManageTokenAction{Check: authapi.NewCheck(q.Caller()), IdentityID: identity}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	if args.Duration == 0 {
		args.Duration = apphost.DefaultTokenDuration
	}

	mod.log.Logv(1, "creating token for %v valid for %v", identity, args.Duration)

	token, err := mod.CreateAccessToken(identity, args.Duration)
	if err != nil {
		mod.log.Errorv(1, "error creating token for %v: %v", identity, err)
		return ch.Send(astral.Err(err))
	}

	return ch.Send(token)
}
