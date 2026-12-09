package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// SwarmFilesForTest returns the files of the SwarmState of the node, in its own VFS.
func (mod *Module) SwarmFilesForTest() swarmstate.Files {
	return swarmFiles{node: mod.node, repos: mod.Objects}
}

// SwarmStoreForTest returns the SwarmState of the node.
func (mod *Module) SwarmStoreForTest() *swarmstate.Store {
	return mod.swarmState
}

// AbsenceWindowForTest is absenceWindow for the node tests.
const AbsenceWindowForTest = absenceWindow

// ObserveSwarmReadsForTest calls seen with the IDs of each
// user.read_swarm_state_entry call the puller of the node makes, before the
// call.
// note: it replaces a field the pulls read, so a test calls it before the
// node claims, while no pull runs.
func (mod *Module) ObserveSwarmReadsForTest(seen func(peer *astral.Identity, ids []*astral.ObjectID)) {
	read := mod.swarmPuller.Read
	mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, ids []*astral.ObjectID, got func(astral.Object)) error {
		seen(peer, ids)
		return read(ctx, peer, ids, got)
	}
}
