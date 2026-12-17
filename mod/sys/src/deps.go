package sys

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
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

	// note: the ops of other modules still ask these types; wave 5 deletes them.
	mod.Auth.Add(
		authmod.NodeLocal(byManager[*authapi.ConfigureNodeStateAction](mod)),
		authmod.NodeLocal(byLocalManager[*authapi.AdminManageAppsAction](mod)),
	)

	return
}
