package tcp

import (
	"net"
	"testing"
	"time"

	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// connPair returns the two ends of a loopback TCP connection: the dialing end
// and the accepted end.
func connPair(t *testing.T) (dialed, accepted net.Conn) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	type result struct {
		conn net.Conn
		err  error
	}
	acceptCh := make(chan result, 1)
	go func() {
		c, err := listener.Accept()
		acceptCh <- result{c, err}
	}()

	dialed, err = net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { dialed.Close() })

	res := <-acceptCh
	if res.err != nil {
		t.Fatalf("accept: %v", res.err)
	}
	t.Cleanup(func() { res.conn.Close() })

	return dialed, res.conn
}

// TestWrapConnOutboundReportsEndpoints pins that the wrapper of a dialed conn
// carries the real local and remote addresses and reports itself outbound.
func TestWrapConnOutboundReportsEndpoints(t *testing.T) {
	dialed, accepted := connPair(t)

	conn := WrapConn(dialed, true, exonetmod.LinkKeepalive{})

	if got, want := conn.LocalEndpoint().Address(), dialed.LocalAddr().String(); got != want {
		t.Errorf("LocalEndpoint = %v; want %v", got, want)
	}
	if got, want := conn.RemoteEndpoint().Address(), accepted.LocalAddr().String(); got != want {
		t.Errorf("RemoteEndpoint = %v; want %v", got, want)
	}
	if conn.LocalEndpoint().Network() != "tcp" || conn.RemoteEndpoint().Network() != "tcp" {
		t.Errorf("endpoint networks = %v, %v; want tcp", conn.LocalEndpoint().Network(), conn.RemoteEndpoint().Network())
	}
	if !conn.Outbound() {
		t.Error("Outbound = false; want true")
	}
}

// TestWrapConnInboundIsNotOutbound pins that the outbound flag follows the
// argument and that the endpoints are those of the accepted end.
func TestWrapConnInboundIsNotOutbound(t *testing.T) {
	dialed, accepted := connPair(t)

	conn := WrapConn(accepted, false, exonetmod.LinkKeepalive{})

	if conn.Outbound() {
		t.Error("Outbound = true; want false")
	}
	if got, want := conn.RemoteEndpoint().Address(), dialed.LocalAddr().String(); got != want {
		t.Errorf("RemoteEndpoint = %v; want the dialer's address %v", got, want)
	}
}

// TestWrapConnKeepsLinkKeepalive pins that LinkKeepalive returns the pair the
// conn was wrapped with, and that the wrapper still reads and writes through
// the underlying conn.
func TestWrapConnKeepsLinkKeepalive(t *testing.T) {
	dialed, accepted := connPair(t)
	keepalive := exonetmod.LinkKeepalive{Idle: 15 * time.Second, Timeout: 10 * time.Second}

	conn := WrapConn(dialed, true, keepalive)

	if got := conn.LinkKeepalive(); got != keepalive {
		t.Errorf("LinkKeepalive = %v; want %v", got, keepalive)
	}

	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := accepted.Read(buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "ping" {
		t.Errorf("peer read %q; want ping", buf)
	}
}
