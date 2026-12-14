package apphost

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// swarmUser is a user module whose local swarm and node tiers are fixed.
type swarmUser struct {
	usermod.Module
	swarm []*astral.Identity
	tiers map[string]user.Tier // node identity → the tier the test set
}

func (u *swarmUser) LocalSwarm() []*astral.Identity { return u.swarm }

// Holds reads the tier the test set for id as the user module does. An
// identity without a tier holds nothing.
func (u *swarmUser) Holds(id *astral.Identity, action string) bool {
	tier, ok := u.tiers[id.String()]
	return ok && tierHolds(tier, action)
}

// tierHolds reports whether a node of tier holds action, as mod/user Holds
// reads the tiers: ManageSwarmAction is Privileged, ManageUserDataAction is
// Trusted or Privileged.
func tierHolds(tier user.Tier, action string) bool {
	floor := map[string]user.Tier{
		manageSwarmAction:                  user.TierPrivileged,
		"mod.user.manage_user_data_action": user.TierTrusted,
	}[action]
	return floor.IsValid() && tier.IsValid() && slices.Index(user.Tiers, tier) >= slices.Index(user.Tiers, floor)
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
		tiers: map[string]user.Tier{
			self.String():       user.TierMember,
			privileged.String(): user.TierPrivileged,
			trusted.String():    user.TierTrusted,
			member.String():     user.TierMember,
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
