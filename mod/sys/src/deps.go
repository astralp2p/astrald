package sys

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/tree"
)

func (mod *Module) LoadDependencies(ctx *astral.Context) (err error) {
	if err = core.Inject(mod.node, &mod.Deps); err != nil {
		return
	}
	mod.apps = mod.Apphost

	// an appointment that is not saved must fail, not live in memory until a restart
	mod.appointment.Manager.NoLocal = true
	if err = tree.BindPath(ctx, &mod.appointment, mod.Tree.Root(), appointmentPath, true); err != nil {
		return
	}

	// optional — sys runs without the user module and without services
	core.Inject(mod.node, &mod.OptionalDeps)
	core.Inject(mod.node, &mod.ServicesDeps)

	return
}
