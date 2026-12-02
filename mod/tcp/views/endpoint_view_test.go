package tcp

import (
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral/fmt"
)

// note: strips theme color escapes so assertions compare rendered text alone.
var endpointViewANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func endpointViewPlain(s string) string {
	return endpointViewANSI.ReplaceAllString(s, "")
}

func endpointViewParse(t *testing.T) *tcp.Endpoint {
	t.Helper()
	e, err := tcp.ParseEndpoint("192.0.2.1:1791")
	if err != nil {
		t.Fatalf("ParseEndpoint: %v", err)
	}
	return e
}

func TestEndpointViewRenderPrefixesAddress(t *testing.T) {
	v := &EndpointView{Endpoint: endpointViewParse(t)}

	if got, want := endpointViewPlain(v.Render()), "tcp:192.0.2.1:1791"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestEndpointViewRegisteredForEndpoint(t *testing.T) {
	e := endpointViewParse(t)

	v, ok := fmt.ViewFor(e).(*EndpointView)
	if !ok {
		t.Fatalf("ViewFor(*tcp.Endpoint) = %T, want *EndpointView", fmt.ViewFor(e))
	}
	if v.Endpoint != e {
		t.Fatalf("view wraps %p, want %p", v.Endpoint, e)
	}
	if got, want := endpointViewPlain(v.Render()), "tcp:192.0.2.1:1791"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}
