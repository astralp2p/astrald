package nat

import (
	"net"
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nat"
	astralfmt "github.com/astralp2p/astral-go/astral/fmt"
)

var endpointViewANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func natEndpointFixture() *nat.Endpoint {
	return &nat.Endpoint{IP: ip.IP(net.ParseIP("203.0.113.9")), Port: 6000}
}

func TestEndpointViewRenderShowsUDPAddress(t *testing.T) {
	got := endpointViewANSI.ReplaceAllString((&EndpointView{Endpoint: natEndpointFixture()}).Render(), "")

	if want := "udp:203.0.113.9:6000"; got != want {
		t.Fatalf("Render() = %q; want %q", got, want)
	}
}

func TestEndpointViewIsRegisteredForNatEndpoints(t *testing.T) {
	ep := natEndpointFixture()

	if _, ok := astralfmt.ViewFor(ep).(*EndpointView); !ok {
		t.Fatalf("ViewFor(*nat.Endpoint) is %T; want *EndpointView", astralfmt.ViewFor(ep))
	}
	if got := endpointViewANSI.ReplaceAllString(astralfmt.Sprint(ep), ""); got != "udp:203.0.113.9:6000" {
		t.Fatalf("Sprint(*nat.Endpoint) = %q; want %q", got, "udp:203.0.113.9:6000")
	}
}
