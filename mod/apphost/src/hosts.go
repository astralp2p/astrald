package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// appContracts returns the active contracts in the local index that make a
// node a host of app: the hosted_app contracts issued to app. hostOf names the
// host of each. A nil or zero app has none.
//
// why one lookup: OpHosts, PreprocessQuery, IsSwarmApp and isHostedApp find
// the hosts of an app the same way.
// why ZoneNetwork excluded: a host lookup reads only this node's index.
func (mod *Module) appContracts(ctx *astral.Context, app *astral.Identity) ([]*auth.SignedContract, error) {
	// why: a lookup with a zero subject drops its subject filter.
	if app == nil || app.IsZero() {
		return nil, nil
	}
	return mod.Auth.SignedContracts().
		WithSubject(app).
		WithAction(&apphost.HostedAppAction{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
}

// hostOf returns the host that sc, a contract appContracts returns, names:
// the Issuer of a hosted_app contract.
func hostOf(sc *auth.SignedContract) *astral.Identity {
	return sc.Issuer
}
