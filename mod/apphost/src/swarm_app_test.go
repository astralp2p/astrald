package apphost

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// manageUserDataAction is the wire name of the ManageUserDataAction
// management permit.
// todo: a literal until astral-go has the management contracts (next bump).
const manageUserDataAction = "mod.user.manage_user_data_action"

// swarmUser is a user module whose local swarm and node powers are fixed.
type swarmUser struct {
	usermod.Module
	swarm  []*astral.Identity
	powers map[string][]string // node identity → the management permits the test set
}

func (u *swarmUser) LocalSwarm() []*astral.Identity { return u.swarm }

// Holds reports whether the test gave id action.
func (u *swarmUser) Holds(id *astral.Identity, action string) bool {
	return slices.Contains(u.powers[id.String()], action)
}

// TestIsSwarmApp: an app hosted on this node or on a Privileged sibling is a
// swarm app, and an app hosted on a Trusted or Member sibling is not. This node
// is a Member here, so an app hosted on it counts whatever its host's tier.
func TestIsSwarmApp(t *testing.T) {
	self, privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	member, friend := astral.GenerateIdentity(), astral.GenerateIdentity()
	onPrivileged, onTrusted, onMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	local, foreign, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _ := hostsModule(self,
		relayContract(local, self),
		relayContract(onPrivileged, privileged),
		relayContract(onTrusted, trusted),
		relayContract(onMember, member),
		relayContract(foreign, friend),
		contractFor(other, self, "mod.auth.serve_apps_action"),
	)
	mod.User = &swarmUser{
		swarm: []*astral.Identity{self, privileged, trusted, member},
		powers: map[string][]string{
			privileged.String(): {manageSwarmAction},
			trusted.String():    {manageUserDataAction},
		},
	}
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
		{"no relay contract", other, false},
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
