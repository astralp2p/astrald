package objects

import (
	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opGetBlueprintArgs struct {
	Type string `query:"required"`
	Out  string
}

// OpGetBlueprint sends the Blueprint for a single type name. Referenced types are not
// resolved or included — the caller fetches them itself. Primitive types have no
// blueprint and return an error.
func (mod *Module) OpGetBlueprint(ctx *astral.Context, q *routing.IncomingQuery, args opGetBlueprintArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &objectsapi.ReadBlueprintAction{Check: auth.NewCheck(q.Caller()), Type: astral.String8(args.Type)}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	bp, err := mod.GetBlueprint(args.Type)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	return ch.Send(bp)
}
