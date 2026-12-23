package gateway

import (
	"errors"
	"net"
	"testing"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	gatewaymod "github.com/astralp2p/astrald/mod/gateway"
)

const connectNetwork = "tcp"

// connectFixture is a gateway module with one registered node and the
// in-memory far ends of that node's idle conns.
type connectFixture struct {
	mod    *Module
	target *astral.Identity
	node   *registeredNode
	log    *log.Logger
}

func newConnectFixture(t *testing.T) *connectFixture {
	t.Helper()

	id := astral.GenerateIdentity()
	logger := log.New(id)
	f := &connectFixture{
		mod:    &Module{log: logger, configEndpoints: map[string]exonetapi.Endpoint{}},
		target: astral.GenerateIdentity(),
		log:    logger,
	}
	f.node = &registeredNode{Identity: f.target, Nonce: astral.NewNonce()}
	f.mod.registeredNodes.Set(f.target.String(), f.node)
	return f
}

// addIdleConn registers one idle conn on the node and returns it with the
// peer end of its pipe.
func (f *connectFixture) addIdleConn(t *testing.T) (*idleConn, net.Conn) {
	t.Helper()

	gatewayEnd, peerEnd := net.Pipe()
	t.Cleanup(func() { peerEnd.Close() })

	conn := f.node.registerConn(pipeConn{Conn: gatewayEnd}, f.log)
	t.Cleanup(func() { conn.Close() })
	return conn, peerEnd
}

func (f *connectFixture) configureEndpoint() *tcpapi.Endpoint {
	endpoint := &tcpapi.Endpoint{Port: 1795}
	f.mod.configEndpoints[connectNetwork] = endpoint
	return endpoint
}

func channelClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Without a gateway endpoint for the network, no conn is reserved and no
// connector is left behind.
func TestReserveConnFailsWithoutEndpointConfig(t *testing.T) {
	f := newConnectFixture(t)
	conn, _ := f.addIdleConn(t)

	_, err := f.mod.reserveConn(astral.GenerateIdentity(), f.target, connectNetwork)
	if err == nil {
		t.Fatal("reserveConn succeeded without an endpoint config")
	}
	if n := len(f.mod.connectors.Clone()); n != 0 {
		t.Fatalf("connectors = %d, want 0", n)
	}
	if channelClosed(conn.handoffCh) {
		t.Fatal("idle conn was claimed although the reservation failed")
	}
}

func TestReserveConnRefusesUnregisteredTarget(t *testing.T) {
	f := newConnectFixture(t)
	f.configureEndpoint()

	_, err := f.mod.reserveConn(astral.GenerateIdentity(), astral.GenerateIdentity(), connectNetwork)
	if !errors.Is(err, gatewaymod.ErrTargetNotReachable) {
		t.Fatalf("err = %v, want ErrTargetNotReachable", err)
	}
	if n := len(f.mod.connectors.Clone()); n != 0 {
		t.Fatalf("connectors = %d, want 0", n)
	}
}

func TestReserveConnRefusesTargetWithoutUnclaimedConn(t *testing.T) {
	f := newConnectFixture(t)
	f.configureEndpoint()

	// a registered node that holds no idle conn at all
	_, err := f.mod.reserveConn(astral.GenerateIdentity(), f.target, connectNetwork)
	if !errors.Is(err, gatewaymod.ErrTargetNotReachable) {
		t.Fatalf("no conns: err = %v, want ErrTargetNotReachable", err)
	}

	// a conn that an earlier reservation already claimed
	claimed, _ := f.addIdleConn(t)
	if _, ok := f.node.claimConn(); !ok {
		t.Fatal("setup: claimConn found no conn")
	}
	_, err = f.mod.reserveConn(astral.GenerateIdentity(), f.target, connectNetwork)
	if !errors.Is(err, gatewaymod.ErrTargetNotReachable) {
		t.Fatalf("claimed conn: err = %v, want ErrTargetNotReachable", err)
	}
	if !channelClosed(claimed.handoffCh) {
		t.Fatal("setup: conn is not claimed")
	}
	if n := len(f.mod.connectors.Clone()); n != 0 {
		t.Fatalf("connectors = %d, want 0", n)
	}
}

// A reservation hands out the gateway endpoint and a nonce that finds the
// connector, and claims the node's idle conn for it.
func TestReserveConnReservesIdleConn(t *testing.T) {
	f := newConnectFixture(t)
	endpoint := f.configureEndpoint()
	conn, _ := f.addIdleConn(t)
	caller := astral.GenerateIdentity()

	socket, err := f.mod.reserveConn(caller, f.target, connectNetwork)
	if err != nil {
		t.Fatalf("reserveConn: %v", err)
	}
	if socket.Endpoint != endpoint {
		t.Fatalf("socket endpoint = %v, want %v", socket.Endpoint, endpoint)
	}

	c, ok := f.mod.connectorByNonce(socket.Nonce)
	if !ok {
		t.Fatal("no connector for the returned nonce")
	}
	if !c.Identity.IsEqual(caller) {
		t.Fatalf("connector identity = %v, want %v", c.Identity, caller)
	}
	if !c.Target.IsEqual(f.target) {
		t.Fatalf("connector target = %v, want %v", c.Target, f.target)
	}
	if c.takeIdleConn() != conn {
		t.Fatal("connector does not hold the node's idle conn")
	}
	if !channelClosed(conn.handoffCh) {
		t.Fatal("handoffCh is open after the reservation")
	}
}

func TestConnectorCloseClosesReservedConn(t *testing.T) {
	f := newConnectFixture(t)
	conn, peer := f.addIdleConn(t)
	c := &connector{reserved: conn}

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !conn.closed.Load() || !channelClosed(conn.Done()) {
		t.Fatal("reserved conn is still open")
	}
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("peer read succeeded on a closed conn")
	}
}

func TestConnectorCloseLeavesTakenConnOpen(t *testing.T) {
	f := newConnectFixture(t)
	conn, _ := f.addIdleConn(t)
	c := &connector{reserved: conn}

	if c.takeIdleConn() != conn {
		t.Fatal("takeIdleConn did not return the reserved conn")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if conn.closed.Load() || channelClosed(conn.Done()) {
		t.Fatal("Close closed a conn the connector no longer holds")
	}
}
