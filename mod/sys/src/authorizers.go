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
		authmod.NodeLocal(byLocalManager[*user.ClaimNodeAction](mod)),
		authmod.NodeLocal(byManager[*user.FileExpelRequestAction](mod)),
		authmod.NodeLocal(byLocalManager[*user.ManageMnemonicAction](mod)),
		authmod.NodeLocal(byManager[*tree.WriteAction](mod)),
		authmod.NodeLocal(byManager[*dir.SetAliasAction](mod)),
		authmod.NodeLocal(byLocalManager[*apphost.ManageTokenAction](mod)),
		authmod.NodeLocal(byLocalManager[*apphost.ManageHandlerAction](mod)),
		authmod.NodeLocal(byLocalManager[*apphost.CancelQueryAction](mod)),
		authmod.NodeLocal(byLocalManager[*mcp.ManageAgentAction](mod)),
		authmod.NodeLocal(byLocalManager[*messaging.ManageMailboxAction](mod)),
		authmod.NodeLocal(byLocalManager[*authapi.ManageAuthorizerAction](mod)),
		authmod.NodeLocal(byLocalManager[*user.AnswerRequestAction](mod)),
		authmod.NodeLocal(byManager[*vfs.ManageAction](mod)),
		authmod.NodeLocal(byManager[*vfs.ReadAction](mod)),
		authmod.NodeLocal(authmod.Func[*authapi.RegisterSignerAction](mod.isManagerOfUnclaimedNode)),
		authmod.NodeLocal(byManager[*authapi.ConfigureNodeStateAction](mod)),
		authmod.NodeLocal(byLocalManager[*authapi.AdminManageAppsAction](mod)),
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
