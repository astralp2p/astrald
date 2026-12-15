package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

// Config is bound to the tree at /mod/user/config.
//
// Owned is set once a user contract activates and is never cleared by expiry
// or expulsion; see WasOwned.
//
// MembershipsMigrated is set once migrateIndexMemberships has moved the
// Memberships the auth index alone held into SwarmState.
//
// User is the swarm's user: the root issuer of the active contract's chain,
// which a ManageSwarmAction holder may have issued (c4_user). claim writes it
// before the active contract, and the module clears it once the active
// contract is gone (clearSwarmUser); Identity reads it only while an active
// contract is set.
type Config struct {
	ActiveContract      tree.Value[*auth.SignedContract]
	Owned               tree.Value[*astral.Bool]
	MembershipsMigrated tree.Value[*astral.Bool]
	User                tree.Value[*astral.Identity]
}

// FileConfig is read from user.yaml.
//
// note: FileConfig has no field left. The strict decode refuses a user.yaml
// that still sets a removed key (policies, reconcile_interval,
// sibling_sync_interval or sibling_sync_disabled), so that node does not start.
type FileConfig struct{}

var defaultFileConfig = FileConfig{}
