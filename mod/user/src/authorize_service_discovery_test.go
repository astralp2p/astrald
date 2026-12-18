package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// discoveryWalk is authWalk with the manager row of mod/services for
// DiscoverServiceAction.
func discoveryWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, _ := authWalk(t, userID, nodeID)
	authority.Add(authmod.ByRole[*user.SwarmManagerRole, *services.DiscoverServiceAction]())
	return authority
}

// discoveryClause returns a discover_service_action clause that covers the
// discovery of service on any node, delegable delegation hops further.
//
// why a scope: a discovery clause without one covers nothing
// (DiscoverServiceAction.ApplyConstraints).
func discoveryClause(t *testing.T, service astral.String8, delegation uint8) *auth.Clause {
	t.Helper()

	scope := astral.NewBundle()
	rule := &services.DiscoveryRule{Services: []astral.String8{service}}
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		t.Fatalf("build the discovery scope: %v", err)
	}
	return &auth.Clause{
		Type:        astral.String8(services.DiscoverServiceAction{}.ObjectType()),
		Constraints: scope,
		Delegation:  astral.Uint8(delegation),
	}
}

// indexDiscovery indexes an unexpired issuer→subject contract carrying
// discoveryClause of service.
func indexDiscovery(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, service astral.String8, delegation uint8) {
	t.Helper()
	indexClauseObject(t, authority, issuer, subject, discoveryClause(t, service, delegation))
}

// discoversService asks authority whether actor holds DiscoverServiceAction for service on node.
func discoversService(authority *authsrc.Module, actor *astral.Identity, service astral.String8, node *astral.Identity) bool {
	return authority.Authorize(astral.NewContext(nil), &services.DiscoverServiceAction{Check: auth.NewCheck(actor), Service: service, NodeID: node})
}

// TestServiceDiscoveryGrantsTheUserAndPrivilegedNodes: the user and a
// Privileged node discover a service on this node, and a Trusted node, a
// Member and a Privileged node of another user's swarm do not.
func TestServiceDiscoveryGrantsTheUserAndPrivilegedNodes(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, nodeID)
	privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, managerRole)

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"a Privileged node", privileged, true},
		{"a Trusted node", trusted, false},
		{"a Member", member, false},
		{"a Privileged node of another user's swarm", outsider, false},
	} {
		if got := discoversService(authority, c.id, "player", nodeID); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestPrivilegedDiscoveryChainAdmittedOnHostForOtherNode: on Member host h, a
// Privileged node p heads a DiscoverService chain for the services of every
// node. p discovers a service of another node, and the subject of its clause
// discovers the service it names, there and on h, and no other service. A
// host→app link from h gives the app nothing, and a delegable clause from p
// to h carries the discovery on to the app, so the right comes from p's link.
func TestPrivilegedDiscoveryChainAdmittedOnHostForOtherNode(t *testing.T) {
	userID, host := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, host)
	privileged, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	app, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, host, time.Hour)
	indexDiscovery(t, authority, privileged, subject, "player", 0)
	indexDiscovery(t, authority, host, app, "player", 0)

	for _, node := range []*astral.Identity{host, other} {
		if !discoversService(authority, privileged, "player", node) {
			t.Errorf("the Privileged node must discover player on %v", node)
		}
		if !discoversService(authority, subject, "player", node) {
			t.Errorf("the subject of a Privileged node's clause must discover player on %v", node)
		}
		if discoversService(authority, subject, "radio", node) {
			t.Errorf("the subject discovers radio on %v, which its clause does not name", node)
		}
		if discoversService(authority, app, "player", node) {
			t.Errorf("a host→app link from a Member gives the app player on %v", node)
		}
	}

	indexDiscovery(t, authority, privileged, host, "player", 1)

	for _, node := range []*astral.Identity{host, other} {
		if !discoversService(authority, app, "player", node) {
			t.Errorf("the app must discover player on %v through the Privileged link", node)
		}
	}
}

// TestPrivilegedDiscoveryChainAdmittedOnApprover: on node p, the chain
// app ← h ← p that p's approval built admits the app to the service its
// clauses name, on p and on another node, while p holds the manager role, and
// p discovers as the caller too. The same chain on a node that is only a
// Member admits nothing.
func TestPrivilegedDiscoveryChainAdmittedOnApprover(t *testing.T) {
	for name, powers := range map[string][]string{"privileged": {managerRole}, "member": nil} {
		t.Run(name, func(t *testing.T) {
			userID, approver := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := discoveryWalk(t, userID, approver)
			host, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, approver, time.Hour, powers...)
			seedMember(t, authority, userID, host, time.Hour)
			indexDiscovery(t, authority, approver, host, "player", 1)
			indexDiscovery(t, authority, host, app, "player", 0)

			want := len(powers) > 0
			for _, node := range []*astral.Identity{approver, other} {
				if got := discoversService(authority, app, "player", node); got != want {
					t.Errorf("the app discovers player on %v through app ← host ← this node: %v; want %v", node, got, want)
				}
				if got := discoversService(authority, approver, "player", node); got != want {
					t.Errorf("this node as the caller discovers player on %v: %v; want %v", node, got, want)
				}
			}
		})
	}
}

// TestMemberTrustedServiceDiscoveryIsNotHandedOn: neither a Trusted node nor a
// Member discovers a service on this node as itself, and a delegable
// discovery clause either signs gives its subject nothing.
func TestMemberTrustedServiceDiscoveryIsNotHandedOn(t *testing.T) {
	for name, powers := range map[string][]string{"trusted": {trustedRole}, "member": nil} {
		t.Run(name, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := discoveryWalk(t, userID, nodeID)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, signer, time.Hour, powers...)
			indexDiscovery(t, authority, signer, subject, "player", 1)

			if discoversService(authority, signer, "player", nodeID) {
				t.Error("the signer discovers player as itself")
			}
			if discoversService(authority, subject, "player", nodeID) {
				t.Error("the subject discovers player through the signer's clause")
			}
		})
	}
}
