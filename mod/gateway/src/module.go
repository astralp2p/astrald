package gateway

import (
	"context"
	"fmt"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
	"time"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	gatewayClient "github.com/astralp2p/astral-go/api/gateway/client"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/gateway"
	"github.com/astralp2p/astrald/mod/ip"
	"github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/scheduler"
	"github.com/astralp2p/astrald/mod/services"
)

const NetworkName = "gw"

const (
	pingInterval            = 30 * time.Second
	pingTimeout             = 60 * time.Second
	writeTimeout            = 10 * time.Second
	handoffPollInterval     = time.Second
	minIdleConns            = 2
	maxDialFails            = 3
	connectTimeout          = 30 * time.Second
	acceptTimeout           = 30 * time.Second
	pipeIdleTimeout         = 24 * time.Hour     // note: lower it when we will enforce pings on gw links
	endpointTTL             = 7 * 24 * time.Hour // why: matches the self-advertised tcp rows; a lapsed gw row then lives at most 7 d at a sibling
	endpointRefreshInterval = 24 * time.Hour     // why: well inside endpointTTL, so a configured gateway's rows never lapse while registered
)

type Deps struct {
	Auth      auth.Module
	Dir       dir.Module
	Exonet    exonetmod.Module
	Nodes     nodes.Module
	Scheduler scheduler.Module
	Services  services.Module
	TCP       tcpmod.Module
	IP        ip.Module
}

type Module struct {
	Deps

	router routing.OpRouter
	config Config
	node   astral.Node
	log    *log.Logger
	ctx    *astral.Context

	gateways        sig.Set[*astral.Identity]
	registered      sig.Map[string, struct{}] // gateways this node holds a registration with, by identity
	registeredNodes sig.Map[string, *registeredNode]
	connectors      sig.Set[*connector]

	configEndpoints map[string]exonetapi.Endpoint
}

var _ gateway.Module = &Module{}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx.IncludeZone(astral.ZoneNetwork)

	if mod.config.Gateway.Enabled {
		mod.startServers(mod.ctx)
	}

	<-mod.Scheduler.Ready()

	// why: exonet parsers register in LoadDependencies, so config endpoints parse only after Ready.
	for _, entry := range mod.config.Gateways {
		mod.addPersistentGateway(entry.ID, mod.parseGatewayEndpoints(entry))
	}

	<-ctx.Done()

	// as a gateway
	for _, c := range mod.connectors.Clone() {
		if err := c.Close(); err != nil {
			mod.log.Error("failed to close connector: %v", err)
		}
	}

	for _, b := range mod.registeredNodes.Values() {
		if err := b.Close(); err != nil {
			mod.log.Error("failed to close registered node: %v", err)
		}
	}

	// as client
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for _, gatewayID := range mod.gateways.Clone() {
		var client = gatewayClient.New(gatewayID, core.NewNodeClient(mod.node))
		if err := client.Unregister(astral.NewContext(sctx)); err != nil {
			mod.log.Error("failed to unregister from gateway: %v", err)
		}
	}

	return nil
}

// Endpoints returns the module's advertised exonet endpoints.
// note: currently a stub; gateway endpoints are resolved via ResolveEndpoints instead.
func (mod *Module) Endpoints() []exonetapi.Endpoint {
	var list = make([]exonetapi.Endpoint, 0)

	return list
}

func (mod *Module) getGatewayEndpoint(network string) (exonetapi.Endpoint, error) {
	if e, ok := mod.configEndpoints[network]; ok {
		return e, nil
	}

	netConfig, ok := mod.config.Gateway.Networks[network]
	if !ok {
		return nil, fmt.Errorf("no gateway config for network %v", network)
	}

	candidates := mod.IP.PublicIPCandidates()
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no public IP available for gateway network %v", network)
	}

	port := astral.Uint16(netConfig.Port)
	switch network {
	case "tcp":
		return &tcpapi.Endpoint{IP: candidates[0], Port: port}, nil
	default:
		return nil, fmt.Errorf("unsupported gateway network: %v", network)
	}
}

func (mod *Module) registeredNodeByIdentity(identity *astral.Identity) (*registeredNode, bool) {
	return mod.registeredNodes.Get(identity.String())
}

func (mod *Module) registeredNodeByNonce(nonce astral.Nonce) (*registeredNode, bool) {
	for _, b := range mod.registeredNodes.Values() {
		if b.Nonce == nonce {
			return b, true
		}
	}
	return nil, false
}

func (mod *Module) connectorByNonce(nonce astral.Nonce) (*connector, bool) {
	for _, c := range mod.connectors.Clone() {
		if c.Nonce == nonce {
			return c, true
		}
	}
	return nil, false
}

// canGateway reports whether this node serves as a gateway.
// note: it is the one reading of Gateway.Enabled that gates service use.
func (mod *Module) canGateway() bool {
	return mod.config.Gateway.Enabled
}

func (mod *Module) addPersistentGateway(gatewayID *astral.Identity, endpoints []exonetapi.Endpoint) {
	mod.gateways.Add(gatewayID)
	mod.storeGatewayEndpoints(gatewayID, endpoints)
	mod.Scheduler.Schedule(mod.NewMaintainGatewayConnectionsTask(gatewayID, endpoints, mod.config.Visibility))
}

func (mod *Module) String() string {
	return gateway.ModuleName
}
