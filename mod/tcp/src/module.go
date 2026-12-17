package tcp

import (
	"context"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"github.com/astralp2p/astrald/mod/ip"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
	"sync"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/nodes"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
)

var _ tcpmod.Module = &Module{}

type Module struct {
	Deps
	config   Config
	settings Settings

	node            astral.Node
	log             *log.Logger
	ctx             *astral.Context
	configEndpoints []exonetapi.Endpoint
	router          routing.OpRouter

	mu sync.Mutex

	server             sig.Switch
	ephemeralListeners sig.Map[astral.Uint16, exonetmod.EphemeralListener]
}

// Settings holds live, tree-bound toggles for the module; values may change at runtime
// without a restart and are observed via Follow.
type Settings struct {
	Listen *tree.Value[*astral.Bool] `tree:"listen"`
	Dial   *tree.Value[*astral.Bool] `tree:"dial"`
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return tcpmod.ModuleName
}

func (mod *Module) acceptAll(ctx context.Context, conn exonetmod.Conn) (shouldStop bool, err error) {
	err = mod.Nodes.EstablishInboundLink(ctx, conn)
	if err != nil {
		return false, err
	}

	return false, nil
}

func (mod *Module) Run(ctx *astral.Context) (err error) {
	mod.ctx = ctx

	err = mod.syncConfig(ctx)
	if err != nil {
		return err
	}

	go func() {
		for v := range mod.settings.Listen.Follow(ctx) {
			mod.server.Set(ctx, v == nil || bool(*v), mod.startServer)
		}
	}()

	<-ctx.Done()

	return nil
}

func (mod *Module) ListenPort() int {
	return mod.config.ListenPort
}

func (mod *Module) endpoints() (list []*nodes.EndpointWithTTL) {
	ips, _ := mod.IP.LocalIPs()
	for _, tip := range ips {
		list = append(list, nodes.NewEndpointWithTTL(&tcpapi.Endpoint{
			IP:   tip,
			Port: astral.Uint16(mod.config.ListenPort),
		}, ip.EndpointTTL(tip)))
	}

	// why: the operator configured these on purpose, whatever their address class.
	for _, e := range mod.configEndpoints {
		list = append(list, nodes.NewEndpointWithTTL(e, ip.PublicEndpointTTL))
	}

	return list
}

func (mod *Module) syncConfig(ctx *astral.Context) error {
	if mod.config.Dial != nil {
		val := astral.Bool(*mod.config.Dial)
		if err := mod.settings.Dial.Set(ctx, &val); err != nil {
			return err
		}
	}

	if mod.config.Listen != nil {
		val := astral.Bool(*mod.config.Listen)
		if err := mod.settings.Listen.Set(ctx, &val); err != nil {
			return err
		}
	}

	return nil
}
