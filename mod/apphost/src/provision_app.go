package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// ProvisionApp mints an App identity with no registration request; see apphost.Module.
func (mod *Module) ProvisionApp(ctx *astral.Context, permits []*authapi.Clause) (*apphost.AccessToken, error) {
	for _, p := range permits {
		if err := authapi.ValidateClause(p, true); err != nil {
			return nil, err
		}
	}
	return mod.provisionApp(ctx, permits)
}
