package objects

import (
	"github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRemoveRepositoryArgs struct {
	Name string `query:"required"`
	In   string
	Out  string
}

func (mod *Module) OpRemoveRepository(ctx *astral.Context, q *routing.IncomingQuery, args opRemoveRepositoryArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &objectsapi.ManageRepositoryAction{
		Check: auth.NewCheck(q.Caller()),
		Repo:  astral.String8(args.Name),
	}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	err = mod.RemoveRepository(args.Name)
	if err != nil {
		return ch.Send(astral.NewError(err.Error()))
	}

	return ch.Send(&astral.Ack{})
}
