package nodes

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/resources"
)

type Loader struct{}

func (Loader) Load(node astral.Node, assets assets.Assets, log *log.Logger) (core.Module, error) {
	var err error
	var mod = &Module{
		node:          node,
		log:           log,
		assets:        assets,
		announceDelay: endpointsAnnounceDelay,
		linkWakeDelay: linkWakeDelay,

		siblingRefreshInterval: defaultSiblingRefreshInterval,
		localRefreshInterval:   defaultLocalRefreshInterval,
		relayContractGrace:     defaultRelayContractGrace,
	}

	// why: before any transport or router can call in, so no path reads a nil mod.ctx.
	mod.initContext(node.Identity())
	mod.resolveRemote = mod.resolveRemoteEndpoints

	if err := assets.LoadYAML(nodes.ModuleName, &mod.config); err != nil && !errors.Is(err, resources.ErrNotFound) {
		return nil, err
	}

	mod.linkPool = NewLinkPool(mod)

	mod.RegisterLinkStrategy(nodes.StrategyBasic, newBasicLinkStrategyFactory(mod))
	mod.RegisterLinkStrategy(nodes.StrategyTor, &TorLinkStrategyFactory{
		mod:     mod,
		network: nodes.StrategyTor,
		config: TorLinkStrategyConfig{
			QuickRetries:      2,
			Retries:           3,
			SignalTimeout:     60 * time.Second,
			BackgroundTimeout: 360 * time.Second,
		},
	})
	mod.RegisterLinkStrategy(nodes.StrategyNAT, &NATLinkStrategyFactory{mod: mod})

	mod.db = &DB{assets.Database()}
	mod.dbResolver = &DBEndpointResolver{mod: mod}
	mod.resolvers.Add(mod.dbResolver)

	err = mod.db.AutoMigrate(&dbEndpoint{}, &dbEndpointHealth{})
	if err != nil {
		return nil, err
	}
	if err = mod.db.backfillDialColumns(); err != nil {
		return nil, err
	}

	mod.router.AddStructPrefix(mod, "Op")

	return mod, err
}

func init() {
	if err := core.RegisterModule(nodes.ModuleName, Loader{}); err != nil {
		panic(err)
	}
}
