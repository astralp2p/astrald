package apphost

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

var _ core.QueryPreprocessor = &Module{}

// PreprocessQuery enriches outgoing queries with relay information.
// For queries targeting an app it discovers the app's hosting nodes through the
// app's contracts (appContracts, hostOf) and registers them as relay candidates
// on the modifier; on a claimed node only current swarm members are candidates
// (isAppHost).
// note: uses a local-only context (ZoneNetwork excluded) to avoid network calls during preprocessing.
func (mod *Module) PreprocessQuery(qm *core.QueryModifier) error {
	ctx := astral.NewContext(nil).WithIdentity(mod.node.Identity()).ExcludeZone(astral.ZoneNetwork)

	// if the query targets an app, find its hosts
	contracts, _ := mod.appContracts(ctx, qm.Query().Target)

	for _, contract := range contracts {
		host := hostOf(contract)
		if host.IsEqual(mod.node.Identity()) || !mod.isAppHost(host) {
			continue
		}
		qm.AddRelay(host)
	}

	return nil
}
