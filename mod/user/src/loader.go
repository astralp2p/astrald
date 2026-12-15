package user

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/resources"
)

type Loader struct{}

func (Loader) Load(node astral.Node, assets assets.Assets, log *log.Logger) (core.Module, error) {
	var err error
	var mod = &Module{
		node:   node,
		log:    log,
		assets: assets,
		ready:  make(chan struct{}),
		file:   defaultFileConfig,
		now:    time.Now,
		after:  time.After,
	}
	mod.reactors = newSwarmReactors(log, mod.now, mod.after)

	if err := assets.LoadYAML(user.ModuleName, &mod.file); err != nil && !errors.Is(err, resources.ErrNotFound) {
		return nil, err
	}

	mod.ctx = astral.NewContext(nil).WithIdentity(node.Identity())

	mod.router.AddStructPrefix(mod, "Op")

	mod.db = &DB{DB: assets.Database(), mod: mod}

	// why users__expulsions stays: nothing reads it. The bans come from
	// SwarmState, and a swarm made before SwarmState is made again, so a ban of
	// that table is not migrated (topics/user-and-swarm.md, "Swarms made before
	// SwarmState").
	err = mod.db.AutoMigrate(&dbMnemonic{})
	if err != nil {
		return nil, err
	}

	return mod, err
}

func init() {
	if err := core.RegisterModule(user.ModuleName, Loader{}); err != nil {
		panic(err)
	}
}
