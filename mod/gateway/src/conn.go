package gateway

import (
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"io"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
)

var _ exonetmod.Conn = (*gatewayConn)(nil)
var _ exonetmod.KeepaliveConn = (*gatewayConn)(nil)

// gatewayConn wraps any io.ReadWriteCloser with gateway endpoint metadata.
type gatewayConn struct {
	io.ReadWriteCloser
	local     exonetapi.Endpoint
	remote    exonetapi.Endpoint
	outbound  bool
	keepalive exonetmod.LinkKeepalive
}

func (c *gatewayConn) LocalEndpoint() exonetapi.Endpoint  { return c.local }
func (c *gatewayConn) RemoteEndpoint() exonetapi.Endpoint { return c.remote }
func (c *gatewayConn) Outbound() bool                     { return c.outbound }

func (c *gatewayConn) LinkKeepalive() exonetmod.LinkKeepalive { return c.keepalive }

func newGatewayConn(conn exonetmod.Conn, local, remote exonetapi.Endpoint, keepalive exonetmod.LinkKeepalive) *gatewayConn {
	return &gatewayConn{ReadWriteCloser: conn, local: local, remote: remote, keepalive: keepalive}
}
