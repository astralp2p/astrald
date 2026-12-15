package apphost

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/user"
)

func (mod *Module) LoadDependencies(ctx *astral.Context) (err error) {
	if err = core.Inject(mod.node, &mod.Deps); err != nil {
		return
	}
	mod.Auth.Add(mod.approveAppRegistrationAuthorizer(), mod.userApproveAppRegistrationAuthorizer())
	mod.Auth.Add(mod.approveCustomRequestAuthorizer(), mod.holderApproveCustomRequestAuthorizer())

	mod.addAuthorizers()

	// optional — apphost can run without user module
	core.Inject(mod.node, &mod.OptionalDeps)
	if mod.User != nil {
		mod.User.AddSwarmReactor("auto_answer", user.ReactOn(mod.autoAnswer))
		mod.User.AddSwarmReactor("mint_app", user.ReactOn(mod.mintApp))
		mod.User.AddSwarmReactor("link_app", user.ReactOn(mod.linkApp))
		mod.User.AddSwarmReactor("host_relays", &hostRelays{mod: mod})
		mod.User.AddSwarmReactor("custom_request", user.ReactOn(mod.closeCustomRequest))
		mod.deliveries = newDeliveries(mod)
	}
	return
}
