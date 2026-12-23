package gateway

import (
	"context"
	"strings"
	"testing"
	"time"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/ip"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	ipmod "github.com/astralp2p/astrald/mod/ip"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// regNodeIP answers PublicIPCandidates with a fixed list.
//
// why: the embedded nil interface satisfies ipmod.Module without implementing
// it. Any method other than PublicIPCandidates panics.
type regNodeIP struct {
	ipmod.Module
	candidates []ip.IP
}

func (m *regNodeIP) PublicIPCandidates() []ip.IP { return m.candidates }

func regNodeParseIP(t *testing.T, s string) ip.IP {
	t.Helper()
	addr, err := ip.ParseIP(s)
	if err != nil {
		t.Fatalf("parse ip %v: %v", s, err)
	}
	return addr
}

// A configured endpoint for the network wins; neither the network config nor
// the ip module is consulted.
func TestGetGatewayEndpointPrefersConfiguredEndpoint(t *testing.T) {
	configured := &tcpapi.Endpoint{IP: regNodeParseIP(t, "203.0.113.7"), Port: 1791}
	// why: Deps.IP stays nil, so a lookup past the configured endpoint panics.
	mod := &Module{configEndpoints: map[string]exonetapi.Endpoint{"tcp": configured}}

	got, err := mod.getGatewayEndpoint("tcp")
	if err != nil {
		t.Fatalf("getGatewayEndpoint: %v", err)
	}
	if got != exonetapi.Endpoint(configured) {
		t.Errorf("got %v, want the configured endpoint %v", got, configured)
	}
}

// A network without a gateway config is refused before any IP lookup.
func TestGetGatewayEndpointRefusesNetworkWithoutConfig(t *testing.T) {
	// why: Deps.IP stays nil, so a lookup past the config check panics.
	mod := &Module{}

	got, err := mod.getGatewayEndpoint("tcp")
	if err == nil || !strings.Contains(err.Error(), "no gateway config for network tcp") {
		t.Fatalf("got %v, %v; want the no gateway config error", got, err)
	}
	if got != nil {
		t.Errorf("got endpoint %v, want nil", got)
	}
}

// A configured network with no public IP candidate is refused.
func TestGetGatewayEndpointRefusesWithoutPublicIP(t *testing.T) {
	mod := &Module{Deps: Deps{IP: &regNodeIP{}}}
	mod.config.Gateway.Networks = map[string]*NetworkConfig{"tcp": {Port: 1791}}

	got, err := mod.getGatewayEndpoint("tcp")
	if err == nil || !strings.Contains(err.Error(), "no public IP available for gateway network tcp") {
		t.Fatalf("got %v, %v; want the no public IP error", got, err)
	}
	if got != nil {
		t.Errorf("got endpoint %v, want nil", got)
	}
}

// The tcp endpoint takes the first public candidate and the configured port.
func TestGetGatewayEndpointUsesFirstPublicIPCandidate(t *testing.T) {
	first, second := regNodeParseIP(t, "203.0.113.7"), regNodeParseIP(t, "198.51.100.9")
	mod := &Module{Deps: Deps{IP: &regNodeIP{candidates: []ip.IP{first, second}}}}
	mod.config.Gateway.Networks = map[string]*NetworkConfig{"tcp": {Port: 1791}}

	got, err := mod.getGatewayEndpoint("tcp")
	if err != nil {
		t.Fatalf("getGatewayEndpoint: %v", err)
	}
	endpoint, ok := got.(*tcpapi.Endpoint)
	if !ok {
		t.Fatalf("got %T, want *tcp.Endpoint", got)
	}
	if endpoint.IP.String() != first.String() || endpoint.Port != 1791 {
		t.Errorf("got %v:%v, want %v:1791", endpoint.IP, endpoint.Port, first)
	}
}

// A configured network other than tcp has no endpoint to build.
func TestGetGatewayEndpointRefusesUnsupportedNetwork(t *testing.T) {
	mod := &Module{Deps: Deps{IP: &regNodeIP{candidates: []ip.IP{regNodeParseIP(t, "203.0.113.7")}}}}
	mod.config.Gateway.Networks = map[string]*NetworkConfig{"udp": {Port: 1791}}

	got, err := mod.getGatewayEndpoint("udp")
	if err == nil || !strings.Contains(err.Error(), "unsupported gateway network: udp") {
		t.Fatalf("got %v, %v; want the unsupported network error", got, err)
	}
	if got != nil {
		t.Errorf("got endpoint %v, want nil", got)
	}
}

// regNodeRun runs the module until the returned stop is called, which cancels
// its context and waits for Run to return.
func regNodeRun(t *testing.T, mod *Module) (stop func()) {
	t.Helper()
	return regNodeRunIn(t, mod, astral.NewContext(context.Background()))
}

// regNodeRunIn is regNodeRun with a caller-built base context.
func regNodeRunIn(t *testing.T, mod *Module, base *astral.Context) (stop func()) {
	t.Helper()
	ctx, cancel := base.WithCancel()
	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()
	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Run did not return within 10s of cancel")
		}
	}
}

// An enabled gateway opens its listener, in the network zone, before the
// scheduler is ready.
func TestRunStartsListenerBeforeSchedulerReady(t *testing.T) {
	node := &identityNode{id: astral.GenerateIdentity()}
	sched := &gatedScheduler{ready: make(chan struct{}), scheduled: make(chan scheduler.Task, 1)}
	tcp := newRegNodeTCP(nil)
	mod := &Module{
		Deps: Deps{Scheduler: sched, TCP: tcp},
		node: node,
		log:  log.New(node.Identity()),
	}
	mod.config.Gateway = GatewayConfig{Enabled: true, Networks: map[string]*NetworkConfig{"tcp": {Port: 1791}}}

	// why: the default zone already includes the network zone, so the base
	// context excludes it and only Run can add it.
	base := astral.NewContext(context.Background()).WithZone(astral.ZoneDevice)
	stop := regNodeRunIn(t, mod, base)
	defer stop()

	select {
	case call := <-tcp.calls:
		if call.port != 1791 {
			t.Errorf("listener port: got %v, want 1791", call.port)
		}
		if call.zone&astral.ZoneNetwork == 0 {
			t.Errorf("listener context zone: got %v, want the network zone", call.zone)
		}
		if call.zone&astral.ZoneDevice == 0 {
			t.Errorf("listener context zone: got %v, want the caller's device zone kept", call.zone)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no listener was created while the scheduler was not ready")
	}
	select {
	case <-sched.ready:
		t.Fatal("the scheduler was ready before the listener was created")
	default:
	}
	close(sched.ready)
}

// A disabled gateway opens no listener.
func TestRunStartsNoListenerWhenGatewayDisabled(t *testing.T) {
	node := &identityNode{id: astral.GenerateIdentity()}
	sched := &gatedScheduler{ready: make(chan struct{}), scheduled: make(chan scheduler.Task, 1)}
	close(sched.ready)
	tcp := newRegNodeTCP(nil)
	mod := &Module{
		Deps: Deps{Scheduler: sched, TCP: tcp},
		node: node,
		log:  log.New(node.Identity()),
	}
	mod.config.Gateway = GatewayConfig{Networks: map[string]*NetworkConfig{"tcp": {Port: 1791}}}

	regNodeRun(t, mod)()

	if len(tcp.calls) != 0 {
		t.Errorf("a disabled gateway created %d listeners, want none", len(tcp.calls))
	}
}
