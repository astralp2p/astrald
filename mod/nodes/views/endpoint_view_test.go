package nodes

import (
	"net"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral/fmt"
)

func endpointViewTCPEndpoint() *tcp.Endpoint {
	return &tcp.Endpoint{IP: ip.IP(net.ParseIP("192.0.2.1").To4()), Port: 1791}
}

func TestEndpointViewRender(t *testing.T) {
	ep := endpointViewTCPEndpoint()
	view := &EndpointView{EndpointWithTTL: nodes.NewEndpointWithTTL(ep)}

	got := view.Render()
	network := strings.Index(got, "tcp:")
	address := strings.Index(got, ep.Address())
	if network < 0 || address < 0 || network > address {
		t.Fatalf("Render() = %q; want %q followed by %q", got, "tcp:", ep.Address())
	}
}

func TestEndpointViewRegisteredByInit(t *testing.T) {
	ewt := nodes.NewEndpointWithTTL(endpointViewTCPEndpoint())

	view, ok := fmt.ViewFor(ewt).(*EndpointView)
	if !ok {
		t.Fatalf("ViewFor(*EndpointWithTTL) = %T; want *EndpointView", fmt.ViewFor(ewt))
	}
	if view.EndpointWithTTL != ewt {
		t.Fatalf("ViewFor(*EndpointWithTTL) wraps %p; want %p", view.EndpointWithTTL, ewt)
	}
}
