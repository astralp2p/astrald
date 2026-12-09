package user

import "github.com/astralp2p/astrald/mod/scheduler"

// SyncNodesTask pushes the expulsions this node holds to a remote identity and
// pulls its alias.
type SyncNodesTask interface {
	scheduler.Task
}
