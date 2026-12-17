package sys

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		byLocalManager[*user.ClaimNodeAction](mod),
		byManager[*user.FileExpelRequestAction](mod),
		byLocalManager[*user.ManageMnemonicAction](mod),
		byManager[*tree.WriteAction](mod),
		byManager[*dir.SetAliasAction](mod),
		byLocalManager[*apphost.ManageTokenAction](mod),
		byLocalManager[*apphost.ManageHandlerAction](mod),
		byLocalManager[*apphost.CancelQueryAction](mod),
		byLocalManager[*mcp.ManageAgentAction](mod),
		byLocalManager[*messaging.ManageMailboxAction](mod),
		byLocalManager[*authapi.ManageAuthorizerAction](mod),

		// why NodeLocal: a contract clause can still name these types, and the manager's appointment must not extend a hop.
		authmod.NodeLocal(byLocalManager[*user.AnswerRequestAction](mod)),
		authmod.NodeLocal(byManager[*vfs.ManageAction](mod)),
		authmod.NodeLocal(byManager[*vfs.ReadAction](mod)),
		authmod.NodeLocal(authmod.Func[*authapi.RegisterSignerAction](mod.isManagerOfUnclaimedNode)),
	}
}

func byManager[T authapi.ActionObject](mod *Module) authmod.Func[T] {
	return func(_ *astral.Context, a T) bool {
		return mod.isManager(a.Actor())
	}
}

func byLocalManager[T authapi.ActionObject](mod *Module) authmod.Func[T] {
	return func(ctx *astral.Context, a T) bool {
		return authmod.IsLocalQuery(ctx) && mod.isManager(a.Actor())
	}
}

func (mod *Module) isManagerOfUnclaimedNode(ctx *astral.Context, a *authapi.RegisterSignerAction) bool {
	return mod.isManager(a.Actor()) && mod.NodeState(ctx) == user.StateUnclaimed
}

func (mod *Module) isManager(actor *astral.Identity) bool {
	manager := mod.Manager()
	return !manager.IsZero() && actor.IsEqual(manager)
}
