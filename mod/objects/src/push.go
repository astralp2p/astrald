package objects

import (
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

// Push pushes the object to the target node. The sender node is derived from the context.
func (mod *Module) Push(ctx *astral.Context, targetID *astral.Identity, obj astral.Object) (err error) {
	if targetID.IsEqual(mod.node.Identity()) {
		return mod.Receive(obj, ctx.Identity())
	}

	return objectscli.New(targetID, core.NewNodeClient(mod.node)).Push(ctx, obj)
}
