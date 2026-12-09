package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user"
)

// SyncNodesTask performs a sync sequence with a single remote node:
// expulsions and alias.
type SyncNodesTask struct {
	remoteIdentity *astral.Identity
	mod            *Module
}

func (mod *Module) NewSyncNodesTask(remoteIdentity *astral.Identity) user.SyncNodesTask {
	return &SyncNodesTask{
		remoteIdentity: remoteIdentity,
		mod:            mod,
	}
}

func (a *SyncNodesTask) String() string {
	return "user.sync_nodes_task"
}

// Run executes the sync sequence against the remote identity in network zone order:
// expulsion push, alias pull.
// Errors from individual steps are logged but do not abort the remaining steps;
// Run always returns nil.
//
// note: no contract is pushed. A contract reaches the remote node through
// SwarmState, and the remote node admits this node (SeeSwarm) only once it
// holds this node's membership, so the alias pull may be refused.
func (a *SyncNodesTask) Run(ctx *astral.Context) error {
	ctx = ctx.IncludeZone(astral.ZoneNetwork)

	remoteIdentity := a.remoteIdentity
	// note: one line per run, so link flapping shows as a run count in the log.
	a.mod.log.Logv(1, "syncing with %v", remoteIdentity)

	a.mod.syncExpulsions(ctx, remoteIdentity)

	err := a.mod.syncAlias(ctx, remoteIdentity)
	if err != nil {
		a.mod.log.Error("error syncing alias of %v: %v", remoteIdentity, err)
	}

	return nil
}
