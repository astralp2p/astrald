package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

// Config is bound to the tree at /mod/user/config.
//
// User is the user of the swarm the active contract belongs to; see Identity.
// Owned is set once a user contract activates and is never cleared by expiry
// or expulsion; see WasOwned.
type Config struct {
	ActiveContract tree.Value[*auth.SignedContract]
	User           tree.Value[*astral.Identity]
	Owned          tree.Value[*astral.Bool]
}
