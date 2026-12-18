package sys

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.ClaimNodeAction](mod.isLocalManager),
		authmod.Func[*user.FileExpelRequestAction](mod.isManager),
		authmod.Func[*user.ManageMnemonicAction](mod.isLocalManager),
		authmod.Func[*tree.WriteAction](mod.isManager),
		authmod.Func[*dir.SetAliasAction](mod.isManager),
		authmod.Func[*apphost.ManageTokenAction](mod.isLocalManager),
		authmod.Func[*apphost.ManageHandlerAction](mod.isLocalManager),
		authmod.Func[*apphost.CancelQueryAction](mod.isLocalManager),
		authmod.Func[*mcp.ManageAgentAction](mod.isLocalManager),
		authmod.Func[*messaging.ManageMailboxAction](mod.isLocalManager),
		authmod.Func[*authapi.ManageAuthorizerAction](mod.isLocalManager),
		authmod.Func[*user.AnswerRequestAction](mod.isLocalManager),
		authmod.Func[*vfs.ManageAction](mod.isManager),
		authmod.Func[*vfs.ReadAction](mod.isManager),
		authmod.Func[*authapi.RegisterSignerAction](mod.isManagerOfUnclaimedNode),
		authmod.Func[*shell.SudoAction](mod.isLocalManagerSudoAsNode),
	}
}

func (mod *Module) isManager(_ *astral.Context, a authapi.Authorizable) bool {
	manager := mod.Manager()
	return !manager.IsZero() && a.Actor().IsEqual(manager)
}

func (mod *Module) isLocalManager(ctx *astral.Context, a authapi.Authorizable) bool {
	return authmod.IsLocalQuery(ctx) && mod.isManager(ctx, a)
}

func (mod *Module) isManagerOfUnclaimedNode(ctx *astral.Context, a *authapi.RegisterSignerAction) bool {
	return mod.isManager(ctx, a) && mod.NodeState(ctx) == user.StateUnclaimed
}

func (mod *Module) isLocalManagerSudoAsNode(ctx *astral.Context, a *shell.SudoAction) bool {
	return mod.isLocalManager(ctx, a) && a.AsID.IsEqual(mod.node.Identity())
}
