package tor

import (
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"net"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/tor"
)

// Type check
var _ exonetmod.Conn = &Conn{}
var _ exonetmod.KeepaliveConn = &Conn{}

// Conn represents a network connection over Tor
type Conn struct {
	net.Conn
	remoteEndpoint *tor.Endpoint
	outbound       bool
	keepalive      exonetmod.LinkKeepalive
}

// LinkKeepalive returns the keepalive timing of links over this connection.
func (conn *Conn) LinkKeepalive() exonetmod.LinkKeepalive {
	return conn.keepalive
}

// LocalEndpoint returns an empty address, since there is no local endpoint in Tor
func (conn *Conn) LocalEndpoint() exonetapi.Endpoint {
	return &tor.Endpoint{}
}

// RemoteEndpoint returns the address of the remote party
func (conn *Conn) RemoteEndpoint() exonetapi.Endpoint {
	if conn.remoteEndpoint == nil || conn.remoteEndpoint.IsZero() {
		return nil // return a generic nil instead of (*tor.Endpoint)(nil)
	}

	return conn.remoteEndpoint
}

// Outbound returns true if the connection is outbound
func (conn *Conn) Outbound() bool {
	return conn.outbound
}

// newConn wraps a standard net.Conn into a astral's net.Conn with the addition of boundness
func newConn(conn net.Conn, remoteEndpoint *tor.Endpoint, outbound bool) *Conn {
	return &Conn{
		Conn:           conn,
		remoteEndpoint: remoteEndpoint,
		outbound:       outbound,
	}
}
