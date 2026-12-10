package provider

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
)

// scopeOf returns the one DiscoveryScope the permit's constraints hold.
func scopeOf(t *testing.T, p *auth.Permit) *services.DiscoveryScope {
	t.Helper()
	objects := p.Constraints.Objects()
	if len(objects) != 1 {
		t.Fatalf("constraints hold %d objects; want one DiscoveryScope", len(objects))
	}
	scope, ok := objects[0].(*services.DiscoveryScope)
	if !ok {
		t.Fatalf("constraint is a %T; want a DiscoveryScope", objects[0])
	}
	return scope
}

// TestDiscoveryPermitScopesTheServicesToAnyNode: the permit names the discovery
// action, passes the node's constraint validation, and allows each named
// service on any node and no other service.
func TestDiscoveryPermitScopesTheServicesToAnyNode(t *testing.T) {
	p := DiscoveryPermit("a", "b")
	if string(p.Action) != (services.ServiceDiscoveryAction{}).ObjectType() {
		t.Fatalf("action %q; want the ServiceDiscovery action", p.Action)
	}
	if err := (services.ServiceDiscoveryAction{}).ValidateConstraints(p.Constraints); err != nil {
		t.Fatalf("the node refuses the constraints: %v", err)
	}
	scope := scopeOf(t, p)
	node := astral.GenerateIdentity()
	for _, name := range []astral.String8{"a", "b"} {
		if !scope.Allows(name, node) {
			t.Errorf("scope refuses %q on a node; want any node", name)
		}
	}
	if scope.Allows("c", node) {
		t.Error("scope allows a service it does not name")
	}
}

// TestDiscoveryPermitOnScopesTheServicesToTheNodesNamed: the permit allows its
// services on the nodes named and on no other node.
func TestDiscoveryPermitOnScopesTheServicesToTheNodesNamed(t *testing.T) {
	named, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	scope := scopeOf(t, DiscoveryPermitOn([]*astral.Identity{named}, "a"))
	if !scope.Allows("a", named) {
		t.Error("scope refuses the named node")
	}
	if scope.Allows("a", other) {
		t.Error("scope allows a node it does not name")
	}
}
