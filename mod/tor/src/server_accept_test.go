package tor

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"github.com/astralp2p/astrald/mod/nodes"
)

// inboundNodes is a nodes module that hands every inbound conn to the test and returns err.
//
// why: the embedded nil interface satisfies nodes.Module without implementing it, so any method
// other than EstablishInboundLink panics.
type inboundNodes struct {
	nodes.Module
	conns chan exonetmod.Conn
	err   error
}

func (n *inboundNodes) EstablishInboundLink(_ context.Context, conn exonetmod.Conn) error {
	n.conns <- conn
	return n.err
}

// logSignal sends each log line that contains match to hit.
type logSignal struct {
	match string
	hit   chan struct{}
}

func (s *logSignal) LogEntry(e *log.Entry) {
	var text string
	for _, o := range e.Objects {
		text += astral.Stringify(o)
	}
	if strings.Contains(text, s.match) {
		select {
		case s.hit <- struct{}{}:
		default:
		}
	}
}

// acceptModule loads a module for the accept loop, with link keepalive values that differ from
// the defaults and inbound links going to the returned nodes module.
func acceptModule(t *testing.T, nodesErr error) (*Module, *inboundNodes, *logLines) {
	t.Helper()

	mod := loadModule(t, "link_idle_ping: 7s\nlink_ping_timeout: 3s\n")
	fake := &inboundNodes{conns: make(chan exonetmod.Conn, 4), err: nodesErr}
	mod.Nodes = fake

	lines := &logLines{}
	mod.log = &log.Logger{}
	mod.log.AddLogger(lines)

	return mod, fake, lines
}

// loopbackListener listens on a free loopback TCP port.
func loopbackListener(t *testing.T) net.Listener {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { l.Close() })

	return l
}

// storeEndpoint marks the onion service as registered.
func storeEndpoint(t *testing.T, srv *Server) {
	t.Helper()

	endpoint, err := Parse(testServiceID + ".onion:1791")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	srv.endpoint.Store(endpoint)
}

// TestAcceptReturnsContextErrorWhenCancelled: a target listener that closes because the context
// ended is an orderly stop, and the endpoint is withdrawn.
func TestAcceptReturnsContextErrorWhenCancelled(t *testing.T) {
	mod, _, _ := acceptModule(t, nil)
	storeEndpoint(t, mod.torServer)

	target := loopbackListener(t)
	target.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := mod.torServer.accept(astral.NewContext(ctx), &listener{target: target}, make(chan error, 1))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("accept error = %v, want %v", err, context.Canceled)
	}
	if endpoint := mod.torServer.Endpoint(); endpoint != nil {
		t.Errorf("onion endpoint = %v after accept returned, want none", endpoint)
	}
}

// TestAcceptListenerFailureMeansServiceDown: a target listener that closes with no cause but a
// failure is reported as the service going down, so the caller registers it again.
func TestAcceptListenerFailureMeansServiceDown(t *testing.T) {
	mod, _, lines := acceptModule(t, nil)
	storeEndpoint(t, mod.torServer)

	target := loopbackListener(t)
	target.Close()

	err := mod.torServer.accept(astral.NewContext(nil), &listener{target: target}, make(chan error, 1))
	if !errors.Is(err, errServiceDown) {
		t.Fatalf("accept error = %v, want %v", err, errServiceDown)
	}
	if !strings.Contains(err.Error(), "accept") {
		t.Errorf("accept error = %q, want it to name the accept", err)
	}
	if endpoint := mod.torServer.Endpoint(); endpoint != nil {
		t.Errorf("onion endpoint = %v after accept returned, want none", endpoint)
	}
	if !lines.contains("accept:") {
		t.Error("the accept failure was not logged")
	}
}

// TestAcceptHandsInboundConnToNodes: each connection Tor forwards reaches the nodes module as an
// inbound conn that carries the configured link keepalive and the client's bytes.
func TestAcceptHandsInboundConnToNodes(t *testing.T) {
	mod, fake, _ := acceptModule(t, nil)
	target := loopbackListener(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)
	go func() {
		result <- mod.torServer.accept(astral.NewContext(ctx), &listener{target: target}, make(chan error, 1))
	}()

	client, err := net.Dial("tcp", target.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	var conn exonetmod.Conn
	select {
	case conn = <-fake.conns:
	case <-time.After(5 * time.Second):
		t.Fatal("the nodes module got no inbound conn")
	}

	if conn.Outbound() {
		t.Error("an accepted conn is reported as outbound")
	}
	keepalive, ok := conn.(exonetmod.KeepaliveConn)
	if !ok {
		t.Fatalf("conn %T does not carry a link keepalive", conn)
	}
	if want := (exonetmod.LinkKeepalive{Idle: 7 * time.Second, Timeout: 3 * time.Second}); keepalive.LinkKeepalive() != want {
		t.Errorf("LinkKeepalive = %+v, want %+v", keepalive.LinkKeepalive(), want)
	}

	if _, err := client.Write([]byte("x")); err != nil {
		t.Fatalf("client write: %v", err)
	}
	buf := make([]byte, 1)
	if _, err := io.ReadFull(conn, buf); err != nil || buf[0] != 'x' {
		t.Errorf("conn read = %q, %v, want the client's byte", buf, err)
	}

	cancel()
	target.Close()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("accept error = %v, want %v", err, context.Canceled)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("accept did not return after its context ended")
	}
}

// TestAcceptLogsFailedInboundHandshake: a nodes module that rejects the conn does not stop the
// accept loop, and the failure is logged.
func TestAcceptLogsFailedInboundHandshake(t *testing.T) {
	mod, fake, _ := acceptModule(t, errors.New("handshake refused"))
	signal := &logSignal{match: "handshake failed", hit: make(chan struct{}, 1)}
	mod.log.AddLogger(signal)

	target := loopbackListener(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	result := make(chan error, 1)
	go func() {
		result <- mod.torServer.accept(astral.NewContext(ctx), &listener{target: target}, make(chan error, 1))
	}()

	client, err := net.Dial("tcp", target.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	select {
	case <-fake.conns:
	case <-time.After(5 * time.Second):
		t.Fatal("the nodes module got no inbound conn")
	}
	select {
	case <-signal.hit:
	case <-time.After(5 * time.Second):
		t.Fatal("the failed handshake was not logged")
	}

	cancel()
	target.Close()

	select {
	case <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("accept did not return after its context ended")
	}
}

// TestOnionTargetNamesTCPListenerAddress: ADD_ONION names a TCP target by its host:port, with
// no network prefix.
func TestOnionTargetNamesTCPListenerAddress(t *testing.T) {
	l := loopbackListener(t)

	if got, want := onionTarget(l), l.Addr().String(); got != want {
		t.Errorf("onionTarget = %q, want %q", got, want)
	}
	if !strings.HasPrefix(onionTarget(l), "127.0.0.1:") {
		t.Errorf("onionTarget = %q, want a loopback host:port", onionTarget(l))
	}
}

// TestStartServerWithoutOnionServerReturns: a module with no onion server has nothing to run.
func TestStartServerWithoutOnionServerReturns(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&Module{}).startServer(context.Background())
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("startServer did not return for a module with no onion server")
	}
}
