package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// todo: reads the tiers until astral-go has the management contracts (next
// bump); the literals then become the ObjectType of user.ManageSwarmAction
// and user.ManageUserDataAction.
const (
	manageSwarmAction    = "mod.user.manage_swarm_action"
	manageUserDataAction = "mod.user.manage_user_data_action"
)

// Holds reports whether id holds action, a management permit. See
// usermod.Module.Holds.
//
// todo: reads the tiers until astral-go has the management contracts (next
// bump): ManageSwarmAction is Privileged, ManageUserDataAction is Trusted or
// Privileged.
func (mod *Module) Holds(id *astral.Identity, action string) bool {
	switch action {
	case manageSwarmAction:
		return mod.atLeast(id, user.TierPrivileged)
	case manageUserDataAction:
		return mod.atLeast(id, user.TierTrusted)
	}
	return false
}
