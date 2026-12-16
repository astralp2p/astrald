package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

var _ core.QueryPreprocessor = &Module{}

// PreprocessQuery enriches outgoing queries with relay information.
// For queries targeting an app it finds the app's hosting nodes, the issuers of
// its hosted_app contracts, and registers them as relay candidates on the modifier; on
// a claimed node only current swarm members are candidates (isAppHost).
// note: uses a local-only context (ZoneNetwork excluded) to avoid network calls during preprocessing.
func (mod *Module) PreprocessQuery(qm *core.QueryModifier) error {
	ctx := astral.NewContext(nil).WithIdentity(mod.node.Identity()).ExcludeZone(astral.ZoneNetwork)

	// if the query targets an app, find its hosts
	contracts, _ := mod.Auth.SignedContracts().
		WithSubject(qm.Query().Target).
		WithAction(&apphost.HostedAppAction{}).
		Find(ctx)

	for _, contract := range contracts {
		if contract.Issuer.IsEqual(mod.node.Identity()) || !mod.isAppHost(contract.Issuer) {
			continue
		}
		qm.AddRelay(contract.Issuer)
	}

	return nil
}
