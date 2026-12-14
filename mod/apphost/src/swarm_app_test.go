package apphost

import (
	"slices"
	"testing"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// manageUserDataAction is the wire name of the ManageUserDataAction
// management permit.
var manageUserDataAction = userapi.ManageUserDataAction{}.ObjectType()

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

// TestIsSwarmAppThroughManageSwarmHost: an app hosted on this node or on a
// ManageSwarmAction holder sibling is a swarm app, and an app hosted on a
// ManageUserDataAction holder or Member sibling is not. This node is a Member
// here, so an app hosted on it counts whatever its host's management
// contracts.
func TestIsSwarmAppThroughManageSwarmHost(t *testing.T) {
	self, swarmManager, dataManager := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	member, friend := astral.GenerateIdentity(), astral.GenerateIdentity()
	onSwarmManager, onDataManager, onMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	local, foreign, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _ := hostsModule(self,
		hostedAppContract(self, local),
		hostedAppContract(swarmManager, onSwarmManager),
		hostedAppContract(dataManager, onDataManager),
		hostedAppContract(member, onMember),
		hostedAppContract(friend, foreign),
		contractFor(other, self, "mod.auth.serve_apps_action"),
	)
	mod.User = &swarmUser{
		swarm: []*astral.Identity{self, swarmManager, dataManager, member},
		powers: map[string][]string{
			swarmManager.String(): {manageSwarmAction},
			dataManager.String():  {manageUserDataAction},
		},
	}
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name string
		app  *astral.Identity
		want bool
	}{
		{"hosted on this node", local, true},
		{"hosted on a ManageSwarmAction holder", onSwarmManager, true},
		{"hosted on a ManageUserDataAction holder", onDataManager, false},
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
