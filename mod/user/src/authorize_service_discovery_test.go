package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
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

// TestServiceDiscoveryRefusesEveryNodeOfTheSwarm pins the ServiceDiscovery row
// of the authorizers matrix through the real auth walk: no node of the swarm
// discovers a service on this node as itself, whatever its tier, and the user
// does.
//
// note: the matrix grants Privileged nodes discovery; until that clause lands
// they are refused with the rest.
func TestServiceDiscoveryRefusesEveryNodeOfTheSwarm(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscovery))
	privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, astral.GenerateIdentity(), outsider, user.TierPrivilegedMember, time.Hour)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, false},
		{"a Privileged node", privileged, false},
		{"a Trusted node", trusted, false},
		{"a Member", member, false},
		{"a Privileged node of another user's swarm", outsider, false},
	} {
		a := discoveryAction(c.id, "player")
		a.NodeID = nodeID
		if got := authority.Authorize(ctx, a); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
