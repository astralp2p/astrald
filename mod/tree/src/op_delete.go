package tree

import (
	"github.com/astralp2p/astral-go/api/auth"
	treeapi "github.com/astralp2p/astral-go/api/tree"
	treecli "github.com/astralp2p/astral-go/api/tree/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

func (mod *Module) OpDelete(ctx *astral.Context, q *routing.IncomingQuery, args treecli.DeleteArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &treeapi.WriteAction{Check: auth.NewCheck(q.Caller()), Path: astral.String16(args.Path)}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	return treecli.NewNodeOps(mod.Root()).Delete(ctx, ch, args)
}
