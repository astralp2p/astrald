package gateway

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/exonet"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
)

type regNodeListenCall struct {
	port    astral.Uint16
	zone    astral.Zone
	handler exonet.EphemeralHandler
}

// regNodeTCP records every CreateEphemeralListener call and answers with err.
//
// why: the embedded nil interface satisfies tcpmod.Module without implementing
// it. Any method other than CreateEphemeralListener panics.
type regNodeTCP struct {
	tcpmod.Module
	err   error
	calls chan regNodeListenCall
}

func newRegNodeTCP(err error) *regNodeTCP {
	return &regNodeTCP{err: err, calls: make(chan regNodeListenCall, 8)}
}

func (m *regNodeTCP) CreateEphemeralListener(ctx *astral.Context, port astral.Uint16, handler exonet.EphemeralHandler) error {
	m.calls <- regNodeListenCall{port: port, zone: ctx.Zone(), handler: handler}
	return m.err
}

func regNodeServerModule(tcp *regNodeTCP, networks map[string]*NetworkConfig) *Module {
	mod := &Module{Deps: Deps{TCP: tcp}, log: log.New(astral.GenerateIdentity())}
	mod.config.Gateway.Networks = networks
	return mod
}

// A tcp network listens on its configured port with the module's handler.
func TestStartServersListensOnConfiguredTCPPort(t *testing.T) {
	tcp := newRegNodeTCP(nil)
	mod := regNodeServerModule(tcp, map[string]*NetworkConfig{"tcp": {Port: 1791}})

	mod.startServers(astral.NewContext(nil))

	if len(tcp.calls) != 1 {
		t.Fatalf("got %d listeners, want 1", len(tcp.calls))
	}
	call := <-tcp.calls
	if call.port != 1791 {
		t.Errorf("port: got %v, want 1791", call.port)
	}
	if call.handler == nil {
		t.Error("the listener has no handler")
	}
}

// A network other than tcp creates no listener.
func TestStartServersSkipsUnsupportedNetwork(t *testing.T) {
	tcp := newRegNodeTCP(nil)
	mod := regNodeServerModule(tcp, map[string]*NetworkConfig{"udp": {Port: 1791}})

	mod.startServers(astral.NewContext(nil))

	if len(tcp.calls) != 0 {
		t.Errorf("got %d listeners, want none", len(tcp.calls))
	}
}

// A listener error is logged and swallowed: startServers returns normally and
// does not retry.
func TestStartServersSwallowsListenerError(t *testing.T) {
	tcp := newRegNodeTCP(errors.New("address in use"))
	mod := regNodeServerModule(tcp, map[string]*NetworkConfig{"tcp": {Port: 1791}})

	mod.startServers(astral.NewContext(nil))

	if len(tcp.calls) != 1 {
		t.Fatalf("got %d listener attempts, want 1", len(tcp.calls))
	}
	if call := <-tcp.calls; call.port != 1791 {
		t.Errorf("port: got %v, want 1791", call.port)
	}
}
