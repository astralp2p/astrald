package nat

import (
	"github.com/astralp2p/astral-go/api/auth"
	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opSetEnabledArgs struct {
	Arg bool
	In  string
	Out string
}

func (mod *Module) OpSetEnabled(ctx *astral.Context, q *routing.IncomingQuery, args opSetEnabledArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &natapi.ConfigureNatAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	val := astral.Bool(args.Arg)
	mod.settings.Enabled.Set(ctx, &val)

	return ch.Send(&astral.Ack{})
}
