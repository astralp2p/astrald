package apphost

import (
	"errors"
	"fmt"
	"slices"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/policy"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// ProvisionApp mints an App identity with no registration request; see
// apphost.Module. sys.register_manager provisions the manager with it.
//
// why the grant permits stay a separate list: writeAppAuthority signs them
// with Delegation zero, as for apphost.register, so the manager cannot pass on
// what it asked to hold on this node only.
// note: sys.register_manager is the only caller and passes allowSudo; a new
// caller passes false unless it provisions the manager.
func (mod *Module) ProvisionApp(ctx *astral.Context, grantPermits, contractPermits []*auth.Permit, allowSudo bool) (*apphostapi.AccessToken, error) {
	for _, p := range slices.Concat(grantPermits, contractPermits) {
		if err := provisionablePermit(p, allowSudo); err != nil {
			return nil, err
		}
	}
	return mod.provisionApp(ctx, withHostingPermits(grantPermits), contractPermits)
}

// provisionablePermit returns why ProvisionApp refuses p: the refusal of
// authmod.RequestablePermit, lifted for mod.auth.sudo_action when allowSudo
// is set.
//
// note: a sudo permit with constraints stays refused, since sudo ignores
// constraints and RequestablePermit refuses it as invalid, not as denied.
func provisionablePermit(p *auth.Permit, allowSudo bool) error {
	err := authmod.RequestablePermit(p)
	if allowSudo && errors.Is(err, authmod.ErrNotRequestable) && string(p.Action) == (auth.SudoAction{}).ObjectType() {
		return nil
	}
	return err
}

// withHostingPermits returns unconstrained ServeApps and UseBlueprints
// permits, followed by the permits the app asked for, as sent, constraints
// included.
//
// why: a registered app is served from this node and syncs the blueprints of
// its types (apps.WithBlueprintSync), so every registration asks for hosting
// and for blueprints.
func withHostingPermits(asked []*auth.Permit) []*auth.Permit {
	serveApps := &auth.Permit{Action: astral.String8(auth.ServeAppsAction{}.ObjectType())}
	useBlueprints := &auth.Permit{Action: astral.String8(auth.UseBlueprintsAction{}.ObjectType())}
	return append([]*auth.Permit{serveApps, useBlueprints}, asked...)
}

// SetPolicyDelegate stores d as the delegate of an apphost policy, or clears
// it when d is nil; see apphost.Module.
func (mod *Module) SetPolicyDelegate(ctx *astral.Context, name string, d *policy.Delegate) error {
	switch name {
	case sysapi.PolicyAppRegister:
		return writePolicyDelegate(ctx, d, &mod.policy.AppRegister)
	}
	return fmt.Errorf("not an apphost policy: %v", name)
}
