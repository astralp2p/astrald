package apphost

import (
	"slices"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// The management permits a test gives a node.
var (
	manageSwarmAction    = userapi.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = userapi.ManageUserDataAction{}.ObjectType()
)

// swarmUser is a user module whose local swarm is fixed.
type swarmUser struct {
	usermod.Module
	swarm []*astral.Identity
}

func (u *swarmUser) LocalSwarm() []*astral.Identity { return u.swarm }

// powerAuth is an auth module whose walk allows a node the management actions
// the test gave it, and nothing else. It reads the contracts of the module it
// wraps.
type powerAuth struct {
	authmod.Module
	powers map[string][]string // node identity → the management permits the test set
}

func (a *powerAuth) Authorize(_ *astral.Context, action authapi.ActionObject) bool {
	return slices.Contains(a.powers[action.Actor().String()], action.ObjectType())
}

// TestIsSwarmApp: an app hosted on this node or on a Privileged sibling is a
// swarm app, and an app hosted on a Trusted or Member sibling is not. This node
// is a Member here, so an app hosted on it counts whatever powers its host holds.
func TestIsSwarmApp(t *testing.T) {
	self, privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	member, friend := astral.GenerateIdentity(), astral.GenerateIdentity()
	onPrivileged, onTrusted, onMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	local, foreign, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _ := hostsModule(self,
		hostedContract(local, self),
		hostedContract(onPrivileged, privileged),
		hostedContract(onTrusted, trusted),
		hostedContract(onMember, member),
		hostedContract(foreign, friend),
		contractFor(other, self, "mod.auth.serve_apps_action"),
	)
	mod.User = &swarmUser{swarm: []*astral.Identity{self, privileged, trusted, member}}
	mod.Auth = &powerAuth{Module: mod.Auth, powers: map[string][]string{
		privileged.String(): {manageSwarmAction},
		trusted.String():    {manageUserDataAction},
	}}
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name string
		app  *astral.Identity
		want bool
	}{
		{"hosted on this node", local, true},
		{"hosted on a Privileged sibling", onPrivileged, true},
		{"hosted on a Trusted sibling", onTrusted, false},
		{"hosted on a Member sibling", onMember, false},
		{"hosted on a friend's node", foreign, false},
		{"no hosted_app contract", other, false},
		{"unknown", astral.GenerateIdentity(), false},
		{"zero", &astral.Identity{}, false},
		{"nil", nil, false},
	} {
		if got := mod.IsSwarmApp(ctx, tc.app); got != tc.want {
			t.Errorf("%s: IsSwarmApp = %v, want %v", tc.name, got, tc.want)
		}
	}

	mod.User = nil
	if mod.IsSwarmApp(ctx, local) {
		t.Error("a node without a user module has a swarm app")
	}
	mod.User = &swarmUser{}
	if mod.IsSwarmApp(ctx, local) {
		t.Error("a node without a swarm has a swarm app")
	}
}
