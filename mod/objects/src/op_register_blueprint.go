package objects

import (
	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRegisterBlueprintArgs struct {
	In  string
	Out string
}

// OpRegisterBlueprint runs in batch mode: reads runtime *astral.Blueprint descriptors
// (struct kind or alias kind) from the channel until EOS or EOF, performs registration for
// each, sends the resulting ObjectID or an error per input. An explicit EOS
// input is answered with a final EOS; a stream ended by EOF is not.
// Refuses network-origin callers: a registered type name is permanent for the whole node.
func (mod *Module) OpRegisterBlueprint(ctx *astral.Context, q *routing.IncomingQuery, args opRegisterBlueprintArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(ctx, &objectsapi.RegisterBlueprintAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	return channel.Batch(ch, func(bp *astral.Blueprint) astral.Object {
		id, regErr := mod.Register(bp)
		if regErr != nil {
			return astral.NewError(regErr.Error())
		}
		return id
	})
}
