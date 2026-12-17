package tree

import (
	"github.com/astralp2p/astral-go/api/auth"
	treeapi "github.com/astralp2p/astral-go/api/tree"
	treecli "github.com/astralp2p/astral-go/api/tree/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

func (mod *Module) OpList(ctx *astral.Context, q *routing.IncomingQuery, args treecli.ListArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// note: a path under a remote mount is walked on the remote node, so a refused caller must not reach the walk.
	if !mod.Auth.Authorize(ctx, &treeapi.ReadAction{Check: auth.NewCheck(q.Caller()), Path: astral.String16(args.Path)}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	return treecli.NewNodeOps(mod.Root()).List(ctx, ch, args)
}
