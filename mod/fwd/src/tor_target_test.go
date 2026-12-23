package fwd

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"

	"github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"github.com/astralp2p/astrald/mod/tor"
)

// note: fakeTorEndpoint is an exonet.Endpoint with a fixed address; only Network and Address carry data.
type fakeTorEndpoint struct {
	exonet.Endpoint
	address string
}

func (e fakeTorEndpoint) Network() string { return "tor" }
func (e fakeTorEndpoint) Address() string { return e.address }

// note: fakeTorConn is an exonetmod.Conn over one end of a net.Pipe; endpoints are unknown.
type fakeTorConn struct {
	net.Conn
}

func (fakeTorConn) Outbound() bool                  { return true }
func (fakeTorConn) LocalEndpoint() exonet.Endpoint  { return nil }
func (fakeTorConn) RemoteEndpoint() exonet.Endpoint { return nil }

// note: fakeTorModule is a tor.Module that records Parse and Dial calls and returns configured results.
// note: Unpack is not used by TorTarget and always fails.
type fakeTorModule struct {
	endpoint exonet.Endpoint
	parseErr error
	conn     exonetmod.Conn
	dialErr  error

	parseNetwork string
	parseAddress string
	dialed       exonet.Endpoint
}

var _ tor.Module = &fakeTorModule{}

func (m *fakeTorModule) Parse(network string, address string) (exonet.Endpoint, error) {
	m.parseNetwork, m.parseAddress = network, address
	if m.parseErr != nil {
		return nil, m.parseErr
	}
	return m.endpoint, nil
}

func (m *fakeTorModule) Dial(_ *astral.Context, endpoint exonet.Endpoint) (exonetmod.Conn, error) {
	m.dialed = endpoint
	if m.dialErr != nil {
		return nil, m.dialErr
	}
	return m.conn, nil
}

func (m *fakeTorModule) Unpack(string, []byte) (exonet.Endpoint, error) {
	return nil, errors.New("unpack is not used")
}

func TestNewTorTargetReportsParseError(t *testing.T) {
	errParse := errors.New("bad onion")
	drv := &fakeTorModule{parseErr: errParse}

	target, err := NewTorTarget(drv, "abc.onion:80", astral.GenerateIdentity())
	if !errors.Is(err, errParse) {
		t.Errorf("err = %v, want %v", err, errParse)
	}
	if target != nil {
		t.Errorf("target = %v, want nil", target)
	}
	if drv.parseNetwork != "tor" || drv.parseAddress != "abc.onion:80" {
		t.Errorf("Parse(%q, %q), want Parse(%q, %q)", drv.parseNetwork, drv.parseAddress, "tor", "abc.onion:80")
	}
}

func TestTorTargetRouteQueryRejectsUnavailableWhenDialFails(t *testing.T) {
	ep := fakeTorEndpoint{address: "abc.onion:80"}
	drv := &fakeTorModule{endpoint: ep, dialErr: errors.New("circuit failed")}
	target, err := NewTorTarget(drv, "abc.onion:80", astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTorTarget: %v", err)
	}

	w := newRecordingWriteCloser()
	ctx := astral.NewContext(context.Background())
	got, err := target.RouteQuery(ctx, astral.Launch(astral.NewQuery(nil, nil, "")), w)

	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeUnavailable {
		t.Errorf("err = %v, want *astral.ErrRejected{Code: CodeUnavailable}", err)
	}
	if got != nil {
		t.Errorf("writer = %v, want nil", got)
	}
	if drv.dialed != exonet.Endpoint(ep) {
		t.Errorf("Dial endpoint = %v, want the parsed endpoint", drv.dialed)
	}
}

func TestTorTargetRouteQueryBridgesBothDirections(t *testing.T) {
	local, peer := net.Pipe()
	t.Cleanup(func() { local.Close(); peer.Close() })

	conn := fakeTorConn{Conn: local}
	drv := &fakeTorModule{endpoint: fakeTorEndpoint{address: "abc.onion:80"}, conn: conn}
	target, err := NewTorTarget(drv, "abc.onion:80", astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTorTarget: %v", err)
	}

	w := newRecordingWriteCloser()
	ctx := astral.NewContext(context.Background())
	out, err := target.RouteQuery(ctx, astral.Launch(astral.NewQuery(nil, nil, "")), w)
	if err != nil {
		t.Fatalf("RouteQuery: %v", err)
	}
	if out != io.WriteCloser(conn) {
		t.Errorf("returned writer = %v, want the dialed conn", out)
	}

	// note: net.Pipe is synchronous, so each write returns only after the other end read it.
	received := make(chan string, 1)
	go func() {
		buf := make([]byte, 5)
		if _, err := io.ReadFull(peer, buf); err != nil {
			received <- "read error: " + err.Error()
			return
		}
		received <- string(buf)
	}()
	if _, err := out.Write([]byte("hello")); err != nil {
		t.Fatalf("write to returned conn: %v", err)
	}
	if got := <-received; got != "hello" {
		t.Errorf("peer received %q, want %q", got, "hello")
	}

	if _, err := peer.Write([]byte("onion")); err != nil {
		t.Fatalf("peer write: %v", err)
	}
	peer.Close()

	awaitClosed(t, w.Done(), "the writer to be closed after the peer closed")
	if got := string(w.written()); got != "onion" {
		t.Errorf("writer received %q, want %q", got, "onion")
	}
}

func TestTorTargetString(t *testing.T) {
	drv := &fakeTorModule{endpoint: fakeTorEndpoint{address: "abc.onion:80"}}
	target, err := NewTorTarget(drv, "abc.onion:80", astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTorTarget: %v", err)
	}

	if got := target.String(); got != "tor://abc.onion:80" {
		t.Errorf("String() = %q, want %q", got, "tor://abc.onion:80")
	}
}
