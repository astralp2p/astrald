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
type Config struct {
	ActiveContract tree.Value[*auth.SignedContract]
	Owned          tree.Value[*astral.Bool]
}

// FileConfig is read from user.yaml.
type FileConfig struct {
}

var defaultFileConfig = FileConfig{}
