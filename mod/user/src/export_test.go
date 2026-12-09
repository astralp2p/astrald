package user

import "github.com/astralp2p/astrald/mod/user/src/swarmstate"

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
