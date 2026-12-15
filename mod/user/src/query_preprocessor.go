package user

import (
	"github.com/astralp2p/astrald/core"
)

var _ core.QueryPreprocessor = &Module{}

// PreprocessQuery attaches routing context to outgoing queries based on the active contract.
// Adds relay nodes: all linked siblings when the target is the swarm's user; all active nodes otherwise.
//
// note: ActiveNodes knows the nodes of the active user alone, so a query to
// another target gets no relays from it.
func (mod *Module) PreprocessQuery(qm *core.QueryModifier) error {
	swarmUser := mod.Identity()
	if swarmUser == nil {
		return nil
	}

	if qm.Query().Target.IsEqual(swarmUser) {
		// if the target is the active user, attach all siblings
		for _, sib := range mod.getSiblings() {
			qm.AddRelay(sib)
		}
	} else {
		// ... otherwise attach all active nodes
		for _, relay := range mod.ActiveNodes(qm.Query().Target) {
			qm.AddRelay(relay)
		}
	}

	return nil
}
