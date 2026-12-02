package tor

import (
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/tor"
	"github.com/astralp2p/astral-go/astral/fmt"
)

// note: strips theme color escapes so assertions compare rendered text alone.
var endpointViewANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// note: a syntactically valid v3 onion service ID; base32 of 35 bytes is canonical, so it round-trips unchanged.
const endpointViewOnion = "pg6mmjiyjmcrsslvykfwnntlaru7p5svn6y2ymmju6nubxndf4pscryd.onion"

func endpointViewPlain(s string) string {
	return endpointViewANSI.ReplaceAllString(s, "")
}

func endpointViewParse(t *testing.T) *tor.Endpoint {
	t.Helper()
	e := &tor.Endpoint{}
	if err := e.UnmarshalText([]byte(endpointViewOnion + ":1791")); err != nil {
		t.Fatalf("UnmarshalText: %v", err)
	}
	return e
}

func TestEndpointViewRenderPrefixesAddress(t *testing.T) {
	v := &EndpointView{Endpoint: endpointViewParse(t)}

	if got, want := endpointViewPlain(v.Render()), "tor:"+endpointViewOnion+":1791"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestEndpointViewRenderZeroEndpointIsUnknown(t *testing.T) {
	v := &EndpointView{Endpoint: &tor.Endpoint{}}

	if got, want := endpointViewPlain(v.Render()), "tor:unknown"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}

func TestEndpointViewRegisteredForEndpoint(t *testing.T) {
	e := endpointViewParse(t)

	v, ok := fmt.ViewFor(e).(*EndpointView)
	if !ok {
		t.Fatalf("ViewFor(*tor.Endpoint) = %T, want *EndpointView", fmt.ViewFor(e))
	}
	if v.Endpoint != e {
		t.Fatalf("view wraps %p, want %p", v.Endpoint, e)
	}
	if got, want := endpointViewPlain(v.Render()), "tor:"+endpointViewOnion+":1791"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}
