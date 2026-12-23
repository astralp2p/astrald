package gateway

import (
	"errors"
	"io"
	"net"
	"testing"

	"github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/gateway"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	gatewaymod "github.com/astralp2p/astrald/mod/gateway"
)

// note: dialForeignEndpoint names the gw network without being a *gateway.Endpoint.
type dialForeignEndpoint struct{}

// astral:blueprint-ignore
func (dialForeignEndpoint) ObjectType() string                 { return "test.gateway.foreign_endpoint" }
func (dialForeignEndpoint) WriteTo(io.Writer) (int64, error)   { return 0, nil }
func (*dialForeignEndpoint) ReadFrom(io.Reader) (int64, error) { return 0, nil }
func (dialForeignEndpoint) Network() string                    { return NetworkName }
func (dialForeignEndpoint) Address() string                    { return "" }
func (dialForeignEndpoint) Pack() []byte                       { return nil }

// note: Dial refuses an endpoint it cannot serve before it contacts any gateway.
func TestDialRefusesUnusableEndpoints(t *testing.T) {
	self := astral.GenerateIdentity()

	tests := []struct {
		name     string
		endpoint exonet.Endpoint
		want     error
	}{
		{"tcp network", &tcp.Endpoint{IP: ip.IP(net.ParseIP("198.51.100.1")), Port: 1791}, exonetmod.ErrUnsupportedNetwork},
		{"foreign gw endpoint", &dialForeignEndpoint{}, exonetmod.ErrUnsupportedNetwork},
		{"self as gateway", gateway.NewEndpoint(self, astral.GenerateIdentity()), gatewaymod.ErrInvalidGateway},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// why: identityNode panics on any call but Identity, so a guard that falls through fails loudly.
			mod := &Module{node: &identityNode{id: self}}

			conn, err := mod.Dial(astral.NewContext(nil), tt.endpoint)
			if !errors.Is(err, tt.want) || conn != nil {
				t.Fatalf("Dial returned (%v, %v); want (nil, %v)", conn, err, tt.want)
			}
		})
	}
}
