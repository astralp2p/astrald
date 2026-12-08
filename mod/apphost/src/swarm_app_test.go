package apphost

import (
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// swarmUser is a user module whose local swarm and tiers are fixed.
type swarmUser struct {
	usermod.Module
	swarm []*astral.Identity
	tiers map[string]user.Tier
}

func (u *swarmUser) LocalSwarm() []*astral.Identity { return u.swarm }

func (u *swarmUser) TierOf(id *astral.Identity) (user.Tier, bool) {
	tier, ok := u.tiers[id.String()]
	return tier, ok
}

func TestIsSwarmApp(t *testing.T) {
	self, friend := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	local, foreign, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	onPrivileged, onTrusted, onMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _ := hostsModule(self,
		relayContract(local, self),
		relayContract(onPrivileged, privileged),
		relayContract(onTrusted, trusted),
		relayContract(onMember, member),
		relayContract(foreign, friend),
		contractFor(other, self, "mod.auth.serve_apps_action"),
	)
	// note: the claim makes this node Privileged; a Member node is tested
	// below as this node.
	mod.User = &swarmUser{
		swarm: []*astral.Identity{self, privileged, trusted, member},
		tiers: map[string]user.Tier{
			self.String():       user.TierPrivilegedMember,
			privileged.String(): user.TierPrivilegedMember,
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

	// why: an app hosted on this node keeps its node's view whatever this
	// node's tier.
	mod.User.(*swarmUser).tiers[self.String()] = user.TierMember
	if !mod.IsSwarmApp(ctx, local) {
		t.Error("an app hosted on a Member node is no swarm app there")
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
