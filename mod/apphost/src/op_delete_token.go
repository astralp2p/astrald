package apphost

import (
	"errors"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"gorm.io/gorm"
)

type opDeleteTokenArgs struct {
	Token astral.String8 `query:"required"`
	Out   string
}

// OpDeleteToken deletes an access token so it no longer authenticates
func (mod *Module) OpDeleteToken(ctx *astral.Context, q *routing.IncomingQuery, args opDeleteTokenArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &apphostapi.ManageTokenAction{Check: authapi.NewCheck(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	if args.Token == "" {
		return ch.Send(astral.NewError("missing token"))
	}

	if err := mod.DeleteAccessToken(string(args.Token)); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ch.Send(astral.NewError("token not found"))
		}
		return ch.Send(astral.Err(err))
	}

	return ch.Send(&astral.Ack{})
}
