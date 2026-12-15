package messaging

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/apphost"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user"
)

type Deps struct {
	Apphost apphost.Module
	Auth    auth.Module
	Crypto  crypto.Module
	Dir     dir.Module
	Objects objects.Module
}

// OptionalDeps are the modules messaging runs without.
//
// why optional: a node without the user module hosts mailboxes too; it has
// no swarm to add a participant's hosted_app contract to.
type OptionalDeps struct {
	User user.Module
}

func (mod *Module) LoadDependencies(ctx *astral.Context) (err error) {
	// why the context is taken here and not in Run: mcp calls into this module
	// from its own Run, and the Run stages start with no order between modules.
	// Deliveries may reach remote participants, so the context carries the
	// network zone like apphost's does.
	mod.ctx = ctx.IncludeZone(astral.ZoneNetwork)

	if err = core.Inject(mod.node, &mod.Deps); err != nil {
		return err
	}

	// why the error is dropped: core.Inject fails on a missing module, and
	// every optional module may be missing.
	_ = core.Inject(mod.node, &mod.OptionalDeps)

	mod.addAuthorizers()

	return nil
}
