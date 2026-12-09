package apphost

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// swarmUser is a user module whose local swarm and Privileged nodes are fixed.
type swarmUser struct {
	usermod.Module
	swarm, privileged []*astral.Identity
}

func (u *swarmUser) LocalSwarm() []*astral.Identity { return u.swarm }

// AtLeast reports the nodes the test made Privileged at or above every floor,
// and every other identity below every floor.
func (u *swarmUser) AtLeast(id *astral.Identity, _ user.Tier) bool {
	return slices.ContainsFunc(u.privileged, id.IsEqual)
}

// TestIsSwarmApp: an app hosted on this node or on a Privileged sibling is a
// swarm app, and an app hosted on a sibling below Privileged is not. This node
// holds no Privileged tier here, so an app hosted on it counts whatever its
// host's tier.
func TestIsSwarmApp(t *testing.T) {
	self, privileged, friend := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	member, onPrivileged, onMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	local, foreign, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _ := hostsModule(self,
		relayContract(local, self),
		relayContract(onPrivileged, privileged),
		relayContract(onMember, member),
		relayContract(foreign, friend),
		contractFor(other, self, "mod.auth.serve_apps_action"),
	)
	mod.User = &swarmUser{
		swarm:      []*astral.Identity{self, privileged, member},
		privileged: []*astral.Identity{privileged},
	}
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name string
		app  *astral.Identity
		want bool
	}{
		{"hosted on this node", local, true},
		{"hosted on a Privileged sibling", onPrivileged, true},
		{"hosted on a sibling below Privileged", onMember, false},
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
