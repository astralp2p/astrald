package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
)

func discoveryAction(actor *astral.Identity, service astral.String8) *services.ServiceDiscoveryAction {
	return &services.ServiceDiscoveryAction{Action: auth.NewAction(actor), Service: service}
}

// TestServiceDiscoveryAllowsTheUser covers the one default holder: the user,
// for every service.
func TestServiceDiscoveryAllowsTheUser(t *testing.T) {
	userID := astral.GenerateIdentity()
	mod := claimedModule(t, userID)
	mod.node = &identityNode{id: astral.GenerateIdentity()}

	for _, service := range []astral.String8{"player", "nat", "contacts-backend"} {
		if !mod.AuthorizeServiceDiscovery(nil, discoveryAction(userID, service)) {
			t.Fatalf("the user must discover %q by default", service)
		}
	}
}

// TestServiceDiscoveryRefusesEveryoneElse: this node, a stranger and a zero
// actor hold nothing by default. A local caller carrying no identity arrives as
// this node (core/router.go).
func TestServiceDiscoveryRefusesEveryoneElse(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := claimedModule(t, astral.GenerateIdentity())
	mod.node = &identityNode{id: nodeID}

	for name, actor := range map[string]*astral.Identity{
		"this node": nodeID,
		"stranger":  astral.GenerateIdentity(),
		"zero":      {},
		"nil":       nil,
	} {
		if mod.AuthorizeServiceDiscovery(nil, discoveryAction(actor, "player")) {
			t.Fatalf("%s must not discover by default", name)
		}
	}
}

// TestServiceDiscoveryAllowsPrivilegedMembersOnThisNode: a Privileged member
// may discover every service on this node, so a node can carry an app's
// discovery to the swarm. It holds nothing for another node. A Trusted member,
// a Member, an expelled member, another user's node and this node itself hold
// nothing.
func TestServiceDiscoveryAllowsPrivilegedMembersOnThisNode(t *testing.T) {
	mod, f := swarmFixture(t)

	on := func(actor, node *astral.Identity) *services.ServiceDiscoveryAction {
		a := discoveryAction(actor, "player")
		a.NodeID = node
		return a
	}
	other := astral.GenerateIdentity()
	cases := []struct {
		name   string
		action *services.ServiceDiscoveryAction
		want   bool
	}{
		{"a Privileged member, on this node", on(f.privileged, f.node), true},
		{"a Trusted member, on this node", on(f.trusted, f.node), false},
		{"a Member, on this node", on(f.member, f.node), false},
		{"a Privileged member, on another node", on(f.privileged, other), false},
		{"a Trusted member, on another node", on(f.trusted, other), false},
		{"an expelled member", on(f.expelled, f.node), false},
		{"another user's node", on(f.outsider, f.node), false},
		// note: this node is Privileged on a claimed node, and still refused.
		{"this node itself", on(f.node, f.node), false},
		{"the user, on another node", on(f.user, other), true},
	}
	for _, c := range cases {
		if got := mod.AuthorizeServiceDiscovery(nil, c.action); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
