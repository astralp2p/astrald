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

// discoveryWalk is connectWalk with AuthorizeServiceDiscovery registered as
// LoadDependencies registers it.
func discoveryWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscovery))
	return authority
}

// indexDiscovery indexes an unexpired issuer→subject contract whose one permit
// covers the discovery of service on any node, delegable delegation hops
// further.
//
// why a scope: a discovery permit without one covers nothing
// (ServiceDiscoveryAction.ApplyConstraints).
func indexDiscovery(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, service astral.String8, delegation uint8) {
	t.Helper()

	scope := astral.NewBundle()
	rule := &services.DiscoveryRule{Services: []astral.String8{service}}
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		t.Fatalf("build the discovery scope: %v", err)
	}
	indexUnchecked(t, authority, &auth.Contract{
		Issuer:  issuer,
		Subject: subject,
		Permits: []*auth.Permit{{
			Action:      astral.String8(services.ServiceDiscoveryAction{}.ObjectType()),
			Constraints: scope,
			Delegation:  astral.Uint8(delegation),
		}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	})
}

// discovers asks authority whether actor may discover service on node.
func discovers(authority *authsrc.Module, actor *astral.Identity, service astral.String8, node *astral.Identity) bool {
	a := discoveryAction(actor, service)
	a.NodeID = node
	return authority.Authorize(astral.NewContext(nil), a)
}

// TestServiceDiscoveryGrantsTheUserAndPrivilegedNodes pins the ServiceDiscovery
// row of the authorizers matrix through the real auth walk: the user and a
// Privileged node discover a service on this node, and a Trusted node, a
// Member and a Privileged node of another user's swarm do not. This node is
// refused though it holds a Privileged membership, as a claimed node does.
func TestServiceDiscoveryGrantsTheUserAndPrivilegedNodes(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, nodeID)
	privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, nodeID, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, astral.GenerateIdentity(), outsider, user.TierPrivilegedMember, time.Hour)

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, false},
		{"a Privileged node", privileged, true},
		{"a Trusted node", trusted, false},
		{"a Member", member, false},
		{"a Privileged node of another user's swarm", outsider, false},
	} {
		if got := discovers(authority, c.id, "player", nodeID); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestPrivilegedServiceDiscoveryClauseRootsChain: a Privileged node heads a
// ServiceDiscovery chain on this node. Its permit gives its subject the
// discovery of the service it names on this node, and of no other service. A
// host→app link from a Member host gives the app nothing, and a delegable
// permit from the Privileged node to that host carries the discovery on to
// the app, so the right comes from the Privileged link. The Privileged clause
// answers for this node's services alone, so no link it heads reaches another
// node's.
func TestPrivilegedServiceDiscoveryClauseRootsChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := discoveryWalk(t, userID, nodeID)
	privileged, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, host, user.TierMember, time.Hour)
	indexDiscovery(t, authority, privileged, subject, "player", 0)
	indexDiscovery(t, authority, host, app, "player", 0)

	if !discovers(authority, subject, "player", nodeID) {
		t.Error("the subject of a Privileged node's permit must discover player here")
	}
	if discovers(authority, subject, "radio", nodeID) {
		t.Error("the subject discovers radio, which its permit does not name")
	}
	if discovers(authority, privileged, "player", astral.GenerateIdentity()) {
		t.Error("the Privileged node discovers a service of another node")
	}
	if discovers(authority, subject, "player", astral.GenerateIdentity()) {
		t.Error("the subject discovers a service of another node through the Privileged link")
	}
	if discovers(authority, app, "player", nodeID) {
		t.Error("a host→app link from a Member must give the app nothing here")
	}

	indexDiscovery(t, authority, privileged, host, "player", 1)

	if !discovers(authority, app, "player", nodeID) {
		t.Error("the app must discover player through the Privileged link")
	}
}

// TestMemberTrustedServiceDiscoveryNodeLocal: neither a Trusted node nor a
// Member discovers a service on this node as itself, and a delegable
// discovery permit either signs gives its subject nothing.
func TestMemberTrustedServiceDiscoveryNodeLocal(t *testing.T) {
	for _, tier := range []user.Tier{user.TierTrusted, user.TierMember} {
		t.Run(string(tier), func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := discoveryWalk(t, userID, nodeID)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			indexMembership(t, authority, userID, signer, tier, time.Hour)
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
