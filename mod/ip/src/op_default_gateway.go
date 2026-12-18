package ip

import (
	"github.com/astralp2p/astral-go/api/auth"
	ipapi "github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opDefaultGatewayArgs struct {
	Out string
}

func (mod *Module) OpDefaultGateway(ctx *astral.Context, q *routing.IncomingQuery, args opDefaultGatewayArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &ipapi.SeeAddressesAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	gw, err := mod.DefaultGateway()
	if err != nil {
		return ch.Send(astral.NewError(err.Error()))
	}

	return ch.Send(&gw)
}
