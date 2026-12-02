package noise

import (
	"context"
	"testing"

	"github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/tcp"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// note: connEndpointsConn is a transport conn that reports fixed endpoints; its other methods are unset.
type connEndpointsConn struct {
	exonetmod.Conn
	local, remote exonet.Endpoint
}

func (c *connEndpointsConn) LocalEndpoint() exonet.Endpoint  { return c.local }
func (c *connEndpointsConn) RemoteEndpoint() exonet.Endpoint { return c.remote }

func TestConnCloseEndsPeerRead(t *testing.T) {
	kA, kB := newKey(t), newKey(t)
	outConn, inConn := newPipeConns(t)

	inbound := startInbound(context.Background(), inConn, kB)
	out, err := HandshakeOutbound(context.Background(), outConn, kB.PubKey(), kA)
	if err != nil {
		t.Fatalf("HandshakeOutbound: %v", err)
	}
	res := awaitInbound(t, inbound)
	if res.err != nil {
		t.Fatalf("HandshakeInbound: %v", res.err)
	}

	if err := out.Close(); err != nil {
		t.Fatalf("outbound Close() = %v; want nil", err)
	}

	// note: the pipe deadline from newPipeConns bounds this read if Close fails to reach the peer.
	p := make([]byte, 16)
	if n, err := res.conn.Read(p); err == nil {
		t.Fatalf("inbound Read after peer Close = (%d, nil); want an error", n)
	}
}

func TestConnLocalEndpointDelegates(t *testing.T) {
	local := &tcp.Endpoint{Port: 1}
	conn := &Conn{conn: &connEndpointsConn{local: local}}

	if got := conn.LocalEndpoint(); got != exonet.Endpoint(local) {
		t.Fatalf("LocalEndpoint() = %v; want the transport's endpoint %v", got, local)
	}
}

func TestConnRemoteEndpointDelegates(t *testing.T) {
	remote := &tcp.Endpoint{Port: 2}
	conn := &Conn{conn: &connEndpointsConn{remote: remote}}

	if got := conn.RemoteEndpoint(); got != exonet.Endpoint(remote) {
		t.Fatalf("RemoteEndpoint() = %v; want the transport's endpoint %v", got, remote)
	}
	if got := (&Conn{conn: &pipeConn{}}).RemoteEndpoint(); got != nil {
		t.Fatalf("RemoteEndpoint() over a transport without endpoints = %v; want nil", got)
	}
}
