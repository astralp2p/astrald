package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

func discoveryAction(actor *astral.Identity, service astral.String8) *services.ServiceDiscoveryAction {
	return &services.ServiceDiscoveryAction{Action: auth.NewAction(actor), Service: service}
}

// TestServiceDiscoveryAllowsTheUser covers the user, who discovers every
// service.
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
//
// why the walk's module: the rule reads the management contracts of every actor but the user
// and this node.
func TestServiceDiscoveryRefusesEveryoneElse(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	_, mod := connectWalk(t, astral.GenerateIdentity(), nodeID)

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

// discoveryWalk is connectWalk with the rules of ServiceDiscovery registered
// as LoadDependencies registers them.
func discoveryWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.serviceDiscoveryAuthorizers()...)
	return authority
}

// discoveryPermit returns a permit that covers the discovery of service on any
// node, delegable delegation hops further.
//
// why a scope: a discovery permit without one covers nothing
// (ServiceDiscoveryAction.ApplyConstraints).
func discoveryPermit(t *testing.T, service astral.String8, delegation uint8) *auth.Permit {
	t.Helper()

	scope := astral.NewBundle()
	rule := &services.DiscoveryRule{Services: []astral.String8{service}}
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		t.Fatalf("build the discovery scope: %v", err)
	}
	return &auth.Permit{
		Action:      astral.String8(services.ServiceDiscoveryAction{}.ObjectType()),
		Constraints: scope,
		Delegation:  astral.Uint8(delegation),
	}
}

// indexDiscovery indexes an unexpired issuer→subject contract carrying
// discoveryPermit of service.
func indexDiscovery(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, service astral.String8, delegation uint8) {
	t.Helper()
	indexPermitObject(t, authority, issuer, subject, discoveryPermit(t, service, delegation))
}

// discovers asks authority whether actor may discover service on node.
func discovers(authority *authsrc.Module, actor *astral.Identity, service astral.String8, node *astral.Identity) bool {
	a := discoveryAction(actor, service)
	a.NodeID = node
	return authority.Authorize(astral.NewContext(nil), a)
}

// TestServiceDiscoveryGrantsTheUserAndSwarmManagers pins the ServiceDiscovery
// row of the authorizers matrix through the real auth walk: the user and a
// ManageSwarmAction holder discover a service on this node, and a ManageUserDataAction holder, a
// Member and a ManageSwarmAction holder of another user's swarm do not. This node is
// refused though it holds ManageSwarmAction, as a claimed node does.
func TestServiceDiscoveryGrantsTheUserAndSwarmManagers(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, nodeID)
	swarmManager, dataManager := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, nodeID, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, manageSwarmAction)

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, false},
		{"a ManageSwarmAction holder", swarmManager, true},
		{"a ManageUserDataAction holder", dataManager, false},
		{"a Member", member, false},
		{"a ManageSwarmAction holder of another user's swarm", outsider, false},
	} {
		if got := discovers(authority, c.id, "player", nodeID); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestSwarmManagerDiscoveryChainAdmittedOnHostForOtherNode: on Member host h, a
// ManageSwarmAction holder p heads a ServiceDiscovery chain for the services of every
// node. p discovers a service of another node, and the subject of its permit
// discovers the service it names, there and on h, and no other service. A
// host→app link from h gives the app nothing, and a delegable permit from p
// to h carries the discovery on to the app, so the right comes from p's link.
//
// why another node: h filters the offerings it carries from another node with
// this rule (mod/services callerView).
func TestSwarmManagerDiscoveryChainAdmittedOnHostForOtherNode(t *testing.T) {
	userID, host := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, host)
	swarmManager, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	app, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, host, time.Hour)
	indexDiscovery(t, authority, swarmManager, subject, "player", 0)
	indexDiscovery(t, authority, host, app, "player", 0)

	for _, node := range []*astral.Identity{host, other} {
		if !discovers(authority, swarmManager, "player", node) {
			t.Errorf("the ManageSwarmAction holder must discover player on %v", node)
		}
		if !discovers(authority, subject, "player", node) {
			t.Errorf("the subject of a ManageSwarmAction holder's permit must discover player on %v", node)
		}
		if discovers(authority, subject, "radio", node) {
			t.Errorf("the subject discovers radio on %v, which its permit does not name", node)
		}
		if discovers(authority, app, "player", node) {
			t.Errorf("a host→app link from a Member gives the app player on %v", node)
		}
	}

	indexDiscovery(t, authority, swarmManager, host, "player", 1)

	for _, node := range []*astral.Identity{host, other} {
		if !discovers(authority, app, "player", node) {
			t.Errorf("the app must discover player on %v through the holder's link", node)
		}
	}
}

// TestSwarmManagerDiscoveryChainAdmittedOnApprover: on ManageSwarmAction holder p, the
// chain app ← h ← p that p's approval built admits the app to the service its
// permits name, on p and on another node, through the issuer clause of p
// (AuthorizeServiceDiscoveryAsIssuer). The same chain on a node that is only
// a Member admits nothing, and p as the caller discovers nothing.
func TestSwarmManagerDiscoveryChainAdmittedOnApprover(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"ManageSwarmAction holder", []string{manageSwarmAction}},
		{"member", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID, approver := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := discoveryWalk(t, userID, approver)
			host, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, approver, time.Hour, c.powers...)
			seedMembership(t, authority, userID, host, time.Hour)
			indexDiscovery(t, authority, approver, host, "player", 1)
			indexDiscovery(t, authority, host, app, "player", 0)

			want := len(c.powers) > 0
			for _, node := range []*astral.Identity{approver, other} {
				if got := discovers(authority, app, "player", node); got != want {
					t.Errorf("the app discovers player on %v through app ← host ← this node: %v; want %v", node, got, want)
				}
				if discovers(authority, approver, "player", node) {
					t.Errorf("this node as the caller discovers player on %v", node)
				}
			}
		})
	}
}

// TestServiceDiscoveryRefusesThisNode: this node as the caller discovers no
// service on any node, though it holds ManageSwarmAction and its issuer clause admits it
// at a chain link. A local caller carrying no identity arrives as this node
// (core/router.go).
func TestServiceDiscoveryRefusesThisNode(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, nodeID)
	seedMember(t, authority, userID, nodeID, time.Hour, manageSwarmAction)

	for _, node := range []*astral.Identity{nodeID, astral.GenerateIdentity(), nil} {
		if discovers(authority, nodeID, "player", node) {
			t.Errorf("this node discovers player on %v; want refused", node)
		}
	}
}

// TestMemberDataManagerServiceDiscoveryNodeLocal: neither a ManageUserDataAction holder nor a
// Member discovers a service on this node as itself, and a delegable
// discovery permit either signs gives its subject nothing.
func TestMemberDataManagerServiceDiscoveryNodeLocal(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"ManageUserDataAction holder", []string{manageUserDataAction}},
		{"member", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := discoveryWalk(t, userID, nodeID)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, signer, time.Hour, c.powers...)
			indexDiscovery(t, authority, signer, subject, "player", 1)

			if discovers(authority, signer, "player", nodeID) {
				t.Error("the signer discovers player as itself")
			}
			if discovers(authority, subject, "player", nodeID) {
				t.Error("the subject discovers player through the signer's permit")
			}
		})
	}
}
