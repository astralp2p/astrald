package tor

import (
	"testing"
	"time"

	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// resolveEndpoints drains the channel ResolveEndpoints returns for nodeID.
func resolveEndpoints(t *testing.T, mod *Module, nodeID *astral.Identity) []*nodesapi.EndpointWithTTL {
	t.Helper()

	ch, err := mod.ResolveEndpoints(astral.NewContext(nil), nodeID)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}

	var out []*nodesapi.EndpointWithTTL
	for e := range ch {
		out = append(out, e)
	}
	return out
}

// resolverModule loads a module for the local identity with an onion endpoint registered.
func resolverModule(t *testing.T) (*Module, *astral.Identity) {
	t.Helper()

	mod := loadModule(t, "")
	local := astral.GenerateIdentity()
	mod.node = testNode{id: local}

	endpoint, err := Parse(testServiceID + ".onion:1791")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	mod.torServer.endpoint.Store(endpoint)

	return mod, local
}

// TestResolveEndpointsAdvertisesOnionEndpointWithTTL: the local node's onion endpoint is
// advertised for 90 days.
func TestResolveEndpointsAdvertisesOnionEndpointWithTTL(t *testing.T) {
	mod, local := resolverModule(t)

	got := resolveEndpoints(t, mod, local)
	if len(got) != 1 {
		t.Fatalf("got %d endpoints, want 1", len(got))
	}
	if want := testServiceID + ".onion:1791"; got[0].Endpoint.Address() != want {
		t.Errorf("endpoint = %v, want %v", got[0].Endpoint.Address(), want)
	}
	if want := astral.Uint32((90 * 24 * time.Hour) / time.Second); got[0].TTL == nil || *got[0].TTL != want {
		t.Errorf("TTL = %v, want %v seconds", got[0].TTL, want)
	}
}

// TestResolveEndpointsAdvertisesNothingWhenListenIsOff: with the listen setting off, the endpoint
// stays unadvertised even while the onion service is registered.
func TestResolveEndpointsAdvertisesNothingWhenListenIsOff(t *testing.T) {
	mod, local := resolverModule(t)

	off := astral.Bool(false)
	if err := mod.settings.Listen.Set(astral.NewContext(nil), &off); err != nil {
		t.Fatalf("set listen: %v", err)
	}

	if got := resolveEndpoints(t, mod, local); len(got) != 0 {
		t.Errorf("got %d endpoints with listen off, want 0", len(got))
	}
}

// TestResolveEndpointsAdvertisesNothingWithoutService: a foreign identity, a module with no onion
// server and a server with no registered endpoint each get an empty channel.
func TestResolveEndpointsAdvertisesNothingWithoutService(t *testing.T) {
	t.Run("foreign identity", func(t *testing.T) {
		mod, _ := resolverModule(t)

		if got := resolveEndpoints(t, mod, astral.GenerateIdentity()); len(got) != 0 {
			t.Errorf("got %d endpoints for a foreign node, want 0", len(got))
		}
	})

	t.Run("no onion server", func(t *testing.T) {
		mod, local := resolverModule(t)
		mod.torServer = nil

		if got := resolveEndpoints(t, mod, local); len(got) != 0 {
			t.Errorf("got %d endpoints with no server, want 0", len(got))
		}
	})

	t.Run("service down", func(t *testing.T) {
		mod, local := resolverModule(t)
		mod.torServer.endpoint.Store(nil)

		if got := resolveEndpoints(t, mod, local); len(got) != 0 {
			t.Errorf("got %d endpoints with the service down, want 0", len(got))
		}
	})
}
