package ip

import (
	"maps"
	"net"
	"slices"
	"testing"
)

// netAddrStrings returns the sorted string form of every address of every
// interface, keyed by interface name.
func netAddrStrings(byIface map[string][]net.Addr) map[string][]string {
	out := make(map[string][]string, len(byIface))
	for name, addrs := range byIface {
		strs := make([]string, 0, len(addrs))
		for _, addr := range addrs {
			strs = append(strs, addr.String())
		}
		slices.Sort(strs)
		out[name] = strs
	}
	return out
}

// netHostInterfaceAddrs reads the expected map straight from the host. An
// interface whose Addrs() fails is absent.
func netHostInterfaceAddrs(t *testing.T) map[string][]string {
	t.Helper()

	ifaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("host interfaces unavailable: %v", err)
	}

	byIface := make(map[string][]net.Addr, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		byIface[iface.Name] = addrs
	}
	return netAddrStrings(byIface)
}

// TestDefaultNetInterfaceAddrsMatchesHostInterfaces: the map has one entry per
// host interface whose addresses can be listed, keyed by interface name, with
// exactly that interface's addresses.
//
// note: the expectation is read from the host, so the test holds on any host.
// why: a host interface can change between the two reads (DHCP, IPv6 privacy
// addresses, container veths), so a mismatch is retried once before failing.
func TestDefaultNetInterfaceAddrsMatchesHostInterfaces(t *testing.T) {
	var got, want map[string][]string
	for range 2 {
		want = netHostInterfaceAddrs(t)

		byIface, err := defaultNetInterfaceAddrs()
		if err != nil {
			t.Fatalf("defaultNetInterfaceAddrs: %v", err)
		}
		got = netAddrStrings(byIface)

		if maps.EqualFunc(got, want, slices.Equal) {
			return
		}
	}

	gotNames := slices.Sorted(maps.Keys(got))
	wantNames := slices.Sorted(maps.Keys(want))
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("interface names = %v; want %v", gotNames, wantNames)
	}
	for _, name := range wantNames {
		if !slices.Equal(got[name], want[name]) {
			t.Errorf("interface %q has addresses %v; want %v", name, got[name], want[name])
		}
	}
}
