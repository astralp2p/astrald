package apphost

import (
	"errors"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// ProvisionApp mints an App identity with no registration request; see
// apphost.Module. sys.register_manager provisions the manager with it.
//
// note: sys.register_manager is the only caller and passes allowSudo; a new
// caller passes false unless it provisions the manager.
func (mod *Module) ProvisionApp(ctx *astral.Context, permits []*authapi.Permit, allowSudo bool) (*apphost.AccessToken, error) {
	for _, p := range permits {
		if err := provisionablePermit(p, allowSudo); err != nil {
			return nil, err
		}
	}
	return mod.provisionApp(ctx, permits)
}

// provisionablePermit returns why ProvisionApp refuses p: the refusal of
// authmod.RequestablePermit, lifted for mod.auth.sudo_action when allowSudo
// is set.
//
// note: a sudo permit with constraints stays refused, since sudo ignores
// constraints and RequestablePermit refuses it as invalid, not as denied.
func provisionablePermit(p *authapi.Permit, allowSudo bool) error {
	err := authmod.RequestablePermit(p)
	if allowSudo && errors.Is(err, authmod.ErrNotRequestable) && string(p.Action) == (authapi.SudoAction{}).ObjectType() {
		return nil
	}
	return err
}
