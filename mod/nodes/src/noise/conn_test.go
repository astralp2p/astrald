package noise

import (
	"context"
	"errors"
	"io"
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

	// note: the pipe deadline from newPipeConns turns a Close that fails to reach the peer into a deadline error.
	// note: the check rejects that deadline error; only the error of a closed transport passes.
	p := make([]byte, 16)
	if n, err := res.conn.Read(p); !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("inbound Read after peer Close = (%d, %v); want io.EOF or io.ErrClosedPipe", n, err)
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
