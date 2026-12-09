package user

import "github.com/astralp2p/astrald/mod/user/src/swarmstate"

// SwarmFilesForTest returns the files of the SwarmState of the node, in its own VFS.
func (mod *Module) SwarmFilesForTest() swarmstate.Files {
	return swarmFiles{node: mod.node, repos: mod.Objects}
}
