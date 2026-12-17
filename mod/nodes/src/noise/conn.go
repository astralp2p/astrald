package noise

import (
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/brontide"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

var _ exonetmod.Conn = &Conn{}
var _ exonetmod.KeepaliveConn = &Conn{}

// Conn is a net.SecureConn authenticated and ecrypted via the noise_xk protocol
type Conn struct {
	conn     exonetmod.Conn
	brontide *brontide.Conn
}

func (conn *Conn) Read(p []byte) (n int, err error) {
	return conn.brontide.Read(p)
}

func (conn *Conn) Write(p []byte) (n int, err error) {
	return conn.brontide.Write(p)
}

func (conn *Conn) Close() error {
	return conn.brontide.Close()
}

func (conn *Conn) Outbound() bool {
	return conn.conn.Outbound()
}

func (conn *Conn) LocalEndpoint() exonetapi.Endpoint {
	return conn.conn.LocalEndpoint()
}

func (conn *Conn) RemoteEndpoint() exonetapi.Endpoint {
	return conn.conn.RemoteEndpoint()
}

func (conn *Conn) LocalIdentity() *astral.Identity {
	return astral.IdentityFromPubKey(conn.brontide.LocalPub())
}

func (conn *Conn) RemoteIdentity() *astral.Identity {
	return astral.IdentityFromPubKey(conn.brontide.RemotePub())
}

// LinkKeepalive passes on the keepalive timing of the transport conn under the handshake; zero when it sets none.
func (conn *Conn) LinkKeepalive() exonetmod.LinkKeepalive {
	if c, ok := conn.conn.(exonetmod.KeepaliveConn); ok {
		return c.LinkKeepalive()
	}
	return exonetmod.LinkKeepalive{}
}
