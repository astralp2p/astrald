package ip

import (
	"maps"
	"net"
	"slices"
	"testing"
)

// TestDefaultNetInterfaceAddrsMatchesHostInterfaces: the map has one entry per
// host interface whose addresses can be listed, keyed by interface name, with
// that interface's addresses.
//
// note: the expectation is read from the host, so the test holds on any host;
// an interface whose Addrs() fails is absent from both sides.
func TestDefaultNetInterfaceAddrsMatchesHostInterfaces(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("host interfaces unavailable: %v", err)
	}

	want := make(map[string]int, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		want[iface.Name] = len(addrs)
	}

	got, err := defaultNetInterfaceAddrs()
	if err != nil {
		t.Fatalf("defaultNetInterfaceAddrs: %v", err)
	}

	gotNames := slices.Sorted(maps.Keys(got))
	wantNames := slices.Sorted(maps.Keys(want))
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("interface names = %v; want %v", gotNames, wantNames)
	}
	for name, n := range want {
		if len(got[name]) != n {
			t.Errorf("interface %q has %d addresses; want %d", name, len(got[name]), n)
		}
	}
}
