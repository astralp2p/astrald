package ether

import (
	"net"
	"testing"
)

// TestDefaultNetInterfacesMatchesTheHost pins that DefaultNetInterfaces lists the interfaces of
// net.Interfaces in order, with their flags.
func TestDefaultNetInterfacesMatchesTheHost(t *testing.T) {
	want, err := net.Interfaces()
	if err != nil {
		t.Skipf("the host cannot list interfaces: %v", err)
	}

	got, err := DefaultNetInterfaces()
	if err != nil {
		t.Fatalf("DefaultNetInterfaces: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("got %v interfaces; want %v", len(got), len(want))
	}
	for i := range want {
		if got[i].Flags != want[i].Flags {
			t.Errorf("interface %v (%v): flags %v; want %v", i, want[i].Name, got[i].Flags, want[i].Flags)
		}
		if got[i].Addrs == nil {
			t.Errorf("interface %v (%v): Addrs is nil", i, want[i].Name)
		}
	}
}
