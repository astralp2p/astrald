package gateway

import (
	"net"
	"testing"
	"time"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// The wrapper reports the endpoints and the keepalive it was built with, and
// is never outbound.
func TestNewGatewayConnReportsWhatItWasBuiltWith(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	local := exonetapi.Endpoint(&tcpapi.Endpoint{Port: 1})
	remote := exonetapi.Endpoint(&tcpapi.Endpoint{Port: 2})
	keepalive := exonetmod.LinkKeepalive{Idle: 3 * time.Second, Timeout: 4 * time.Second}

	// why: the inner conn claims to be outbound, which the wrapper must not pass on.
	c := newGatewayConn(pipeConn{Conn: a, outbound: true}, local, remote, keepalive)

	if c.LocalEndpoint() != local {
		t.Fatalf("LocalEndpoint = %v, want %v", c.LocalEndpoint(), local)
	}
	if c.RemoteEndpoint() != remote {
		t.Fatalf("RemoteEndpoint = %v, want %v", c.RemoteEndpoint(), remote)
	}
	if c.LinkKeepalive() != keepalive {
		t.Fatalf("LinkKeepalive = %v, want %v", c.LinkKeepalive(), keepalive)
	}
	if c.Outbound() {
		t.Fatal("Outbound = true, want false")
	}
}
