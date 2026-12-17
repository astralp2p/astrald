package sys

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/tree"
)

func (mod *Module) LoadDependencies(ctx *astral.Context) (err error) {
	if err = core.Inject(mod.node, &mod.Deps); err != nil {
		return
	}
	mod.apps = mod.Apphost

	// why NoLocal: an appointment that is not saved must fail, not survive in
	// memory until a restart reopens fresh.
	mod.appointment.Manager.NoLocal = true
	if err = tree.BindPath(ctx, &mod.appointment, mod.Tree.Root(), appointmentPath, true); err != nil {
		return
	}

	// optional — sys runs without the user module
	core.Inject(mod.node, &mod.OptionalDeps)

	// why NodeLocal: the manager is a record of this node, and a contract chain
	// must not extend it a hop.
	mod.Auth.Add(
		authmod.NodeLocal(authmod.Func[*authapi.ConfigureNodeStateAction](mod.AuthorizeConfigureNodeState)),
		authmod.NodeLocal(authmod.Func[*vfs.ManageAction](mod.AuthorizeVFSManage)),
		authmod.NodeLocal(authmod.Func[*vfs.ReadAction](mod.AuthorizeVFSRead)),
		authmod.NodeLocal(authmod.Func[*authapi.RegisterSignerAction](mod.AuthorizeRegisterSigner)),
		authmod.NodeLocal(authmod.Func[*authapi.AdminManageAppsAction](mod.AuthorizeAdminManageApps)),
		authmod.NodeLocal(authmod.Func[*user.AnswerRequestAction](mod.AuthorizeAnswerRequest)),
	)

	return
}
