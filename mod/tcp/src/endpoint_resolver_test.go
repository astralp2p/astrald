package tcp

import (
	"testing"
	"time"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	ipmod "github.com/astralp2p/astrald/mod/ip"
)

// resolverModule returns a Module that resolves for local, with an unbound
// listen setting holding listen when non-nil.
func resolverModule(t *testing.T, local *astral.Identity, listen *astral.Bool) *Module {
	t.Helper()

	configured, err := tcp.ParseEndpoint("8.8.8.8:1791")
	if err != nil {
		t.Fatalf("ParseEndpoint: %v", err)
	}

	mod := &Module{
		node:            &identityNode{id: local},
		config:          Config{ListenPort: 1791},
		settings:        Settings{Listen: &tree.Value[*astral.Bool]{}},
		configEndpoints: []exonetapi.Endpoint{configured},
	}
	mod.IP = localIPs{ips: parseIPs("192.168.1.2")}

	if listen != nil {
		if err := mod.settings.Listen.Set(astral.NewContext(nil), listen); err != nil {
			t.Fatalf("set listen: %v", err)
		}
	}

	return mod
}

func drainEndpoints(t *testing.T, mod *Module, nodeID *astral.Identity) (got []*nodesapi.EndpointWithTTL) {
	t.Helper()

	ch, err := mod.ResolveEndpoints(astral.NewContext(nil), nodeID)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}
	for e := range ch {
		got = append(got, e)
	}

	return got
}

// TestResolveEndpointsIgnoresOtherNodes pins that only the local node has
// endpoints to advertise.
func TestResolveEndpointsIgnoresOtherNodes(t *testing.T) {
	local, other := astral.GenerateIdentity(), astral.GenerateIdentity()

	if got := drainEndpoints(t, resolverModule(t, local, nil), other); len(got) != 0 {
		t.Fatalf("got %v endpoints for another node; want none", len(got))
	}
}

// TestResolveEndpointsListenOffAdvertisesNothing pins that a node that does
// not listen advertises no endpoints.
func TestResolveEndpointsListenOffAdvertisesNothing(t *testing.T) {
	local := astral.GenerateIdentity()
	off := astral.Bool(false)

	if got := drainEndpoints(t, resolverModule(t, local, &off), local); len(got) != 0 {
		t.Fatalf("got %v endpoints with listen off; want none", len(got))
	}
}

// TestResolveEndpointsAdvertisesLocalAndConfigured pins that the local node
// advertises its interface addresses on the listen port with the local TTL,
// then the configured endpoints with the public TTL.
func TestResolveEndpointsAdvertisesLocalAndConfigured(t *testing.T) {
	local := astral.GenerateIdentity()
	on := astral.Bool(true)

	for name, listen := range map[string]*astral.Bool{"listen unset": nil, "listen on": &on} {
		t.Run(name, func(t *testing.T) {
			got := drainEndpoints(t, resolverModule(t, local, listen), local)

			want := []struct {
				address string
				ttl     time.Duration
			}{
				{"192.168.1.2:1791", ipmod.LocalEndpointTTL},
				{"8.8.8.8:1791", ipmod.PublicEndpointTTL},
			}
			if len(got) != len(want) {
				t.Fatalf("got %v endpoints; want %v", len(got), len(want))
			}
			for i, w := range want {
				if got[i].Address() != w.address {
					t.Errorf("endpoint %v = %v; want %v", i, got[i].Address(), w.address)
				}
				if got[i].TTL == nil || time.Duration(*got[i].TTL)*time.Second != w.ttl {
					t.Errorf("endpoint %v TTL = %v; want %v", i, got[i].TTL, w.ttl)
				}
			}
		})
	}
}
