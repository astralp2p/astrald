package ip

import (
	"regexp"
	"testing"

	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/astral/fmt"
)

// note: strips theme color escapes so assertions compare rendered text alone.
var ipViewANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func ipViewPlain(s string) string {
	return ipViewANSI.ReplaceAllString(s, "")
}

func ipViewParse(t *testing.T, s string) *ip.IP {
	t.Helper()
	a, err := ip.ParseIP(s)
	if err != nil {
		t.Fatalf("ParseIP(%q): %v", s, err)
	}
	return &a
}

func TestIPViewRenderAddress(t *testing.T) {
	for _, addr := range []string{"10.0.0.1", "2001:db8::1"} {
		t.Run(addr, func(t *testing.T) {
			v := IPView{IP: ipViewParse(t, addr)}

			if got := ipViewPlain(v.Render()); got != addr {
				t.Fatalf("Render() = %q, want %q", got, addr)
			}
		})
	}
}

func TestIPViewRegisteredForIP(t *testing.T) {
	a := ipViewParse(t, "10.0.0.1")

	v, ok := fmt.ViewFor(a).(*IPView)
	if !ok {
		t.Fatalf("ViewFor(*ip.IP) = %T, want *IPView", fmt.ViewFor(a))
	}
	if v.IP != a {
		t.Fatalf("view wraps %p, want %p", v.IP, a)
	}
	if got, want := ipViewPlain(v.Render()), "10.0.0.1"; got != want {
		t.Fatalf("Render() = %q, want %q", got, want)
	}
}
