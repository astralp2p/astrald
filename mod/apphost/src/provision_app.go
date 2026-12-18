package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

// ProvisionApp mints an App identity with no registration request; see apphost.Module.
// A failed write returns the error, not a token: the app could not detect that it holds less than it was given.
func (mod *Module) ProvisionApp(ctx *astral.Context, clauses []*authapi.Clause) (*apphost.AccessToken, error) {
	for _, p := range clauses {
		if err := authapi.ValidateClause(p, true); err != nil {
			return nil, err
		}
	}
	hosted, err := mod.storeAppContract(ctx, secp256k1api.New(), nil, clauses...)
	if err != nil {
		return nil, err
	}
	if err = mod.shareAppContract(ctx, hosted); err != nil {
		return nil, err
	}
	return mod.issueToken(hosted.Subject)
}
