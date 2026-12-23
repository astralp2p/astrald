package nodes

import (
	"errors"
	"testing"

	dirapi "github.com/astralp2p/astral-go/api/dir"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// opResolveEndpointsModule returns a module whose directory resolves every name
// to target (or fails with dirErr) and whose only resolver serves rows.
func opResolveEndpointsModule(target *astral.Identity, dirErr error, rows ...*nodesapi.EndpointWithTTL) *Module {
	mod := opLinksModule()
	mod.log = log.New(astral.GenerateIdentity())
	mod.Deps.Dir = &resolvingDir{id: target, err: dirErr}
	mod.resolvers.Add(&stubResolver{rows: rows})
	return mod
}

// TestOpResolveEndpointsAnswersUnknownIdentity: a directory that cannot resolve
// the name answers ErrUnknownIdentity.
func TestOpResolveEndpointsAnswersUnknownIdentity(t *testing.T) {
	mod := opResolveEndpointsModule(nil, errors.New("no such alias"))

	w := newRecordingWriter()
	if err := route(t, mod.OpResolveEndpoints, astral.GenerateIdentity(), "nodes.resolve_endpoints?identity=ghost", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, dirapi.ErrUnknownIdentity)
}

// TestOpResolveEndpointsRefusesZeroIdentity: a name that resolves to the zero
// identity answers ErrZeroIdentity and asks no resolver.
func TestOpResolveEndpointsRefusesZeroIdentity(t *testing.T) {
	row := nodesapi.NewEndpointWithTTL(mustTCP(t, "192.0.2.1:1791"))
	mod := opResolveEndpointsModule(&astral.Identity{}, nil, row)

	w := newRecordingWriter()
	if err := route(t, mod.OpResolveEndpoints, astral.GenerateIdentity(), "nodes.resolve_endpoints?identity=anyone", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	requireRefusal(t, w, astral.ErrZeroIdentity)
}

// TestOpResolveEndpointsStreamsResolvedEndpoints: a resolver that yields two tcp
// endpoints makes the op answer two endpoint_with_ttl objects, then EOS.
func TestOpResolveEndpointsStreamsResolvedEndpoints(t *testing.T) {
	rows := []*nodesapi.EndpointWithTTL{
		nodesapi.NewEndpointWithTTL(mustTCP(t, "192.0.2.1:1791")),
		nodesapi.NewEndpointWithTTL(mustTCP(t, "192.0.2.2:1791")),
	}
	mod := opResolveEndpointsModule(astral.GenerateIdentity(), nil, rows...)

	w := newRecordingWriter()
	if err := route(t, mod.OpResolveEndpoints, astral.GenerateIdentity(), "nodes.resolve_endpoints?identity=peer", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.answers(t)
	if len(got) != 3 {
		t.Fatalf("answered %d objects (%v); want 2 endpoint_with_ttl and EOS", len(got), got)
	}
	for i, want := range []string{"192.0.2.1:1791", "192.0.2.2:1791"} {
		ep, ok := got[i].(*nodesapi.EndpointWithTTL)
		if !ok {
			t.Fatalf("answer %d is %v; want an endpoint_with_ttl", i, got[i])
		}
		if ep.Network() != "tcp" || ep.Address() != want {
			t.Errorf("answer %d is %v:%v; want tcp:%v", i, ep.Network(), ep.Address(), want)
		}
	}
	if _, ok := got[2].(*astral.EOS); !ok {
		t.Errorf("last answer is %v; want EOS", got[2])
	}
}
