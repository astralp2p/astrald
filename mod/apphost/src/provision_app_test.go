package apphost

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/policy"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/lib/policyconf"
)

// note: provisionAppDelegate returns a valid delegate naming a fresh identity.
func provisionAppDelegate() *policy.Delegate {
	return &policy.Delegate{Identity: astral.GenerateIdentity(), Operation: "control.decide_app_register"}
}

// note: a name apphost holds no policy for is an error, and the stored
// delegate stays.
func TestSetPolicyDelegateRefusesAnotherModulesPolicy(t *testing.T) {
	mod := policySetter(true)
	ctx := astral.NewContext(nil)
	kept := provisionAppDelegate()
	if err := mod.policy.AppRegister.Set(ctx, kept); err != nil {
		t.Fatalf("seed: %v", err)
	}

	err := mod.SetPolicyDelegate(ctx, "grant_request", provisionAppDelegate())
	if err == nil || !strings.Contains(err.Error(), "not an apphost policy") {
		t.Fatalf("SetPolicyDelegate(grant_request) = %v; want an error naming no apphost policy", err)
	}
	if got := mod.policy.AppRegister.Get(); got == nil || !got.Identity.IsEqual(kept.Identity) || got.Operation != kept.Operation {
		t.Fatalf("the stored delegate changed to %+v; want %+v", got, kept)
	}
}

// note: the app register policy name stores the delegate the getter then
// returns.
func TestSetPolicyDelegateStoresTheAppRegisterDelegate(t *testing.T) {
	mod := policySetter(true)
	d := provisionAppDelegate()

	if err := mod.SetPolicyDelegate(astral.NewContext(nil), sysapi.PolicyAppRegister, d); err != nil {
		t.Fatalf("SetPolicyDelegate: %v", err)
	}

	got := mod.policy.AppRegister.Get()
	if got.IsZero() || !got.Identity.IsEqual(d.Identity) || got.Operation != d.Operation {
		t.Fatalf("stored %+v; want %+v", got, d)
	}
}

// note: a nil delegate clears the stored one, so GetRegisterAppPolicy selects
// the config value again.
// why: accept_all, because reject_all answers as a refusing delegate does, so
// only an admission shows that the config value decided.
func TestSetPolicyDelegateClearsWithNil(t *testing.T) {
	mod := policySetter(true)
	mod.config.Policies.AppRegister = policyconf.Setting{Mode: policyconf.AcceptAll}
	ctx := astral.NewContext(nil)
	if err := mod.SetPolicyDelegate(ctx, sysapi.PolicyAppRegister, provisionAppDelegate()); err != nil {
		t.Fatalf("SetPolicyDelegate: %v", err)
	}

	if err := mod.SetPolicyDelegate(ctx, sysapi.PolicyAppRegister, nil); err != nil {
		t.Fatalf("SetPolicyDelegate(nil): %v", err)
	}

	if got := mod.policy.AppRegister.Get(); !got.IsZero() {
		t.Fatalf("stored %+v after a clear; want a zero delegate", got)
	}
	if !registerAsk(ctx, mod.GetRegisterAppPolicy()) {
		t.Fatal("the cleared policy did not fall back to the accept_all config value")
	}
}

// note: ProvisionApp answers an access token that authenticates as the app it
// minted, which is neither the node nor the zero identity.
func TestProvisionAppIssuesATokenThatAuthenticates(t *testing.T) {
	mod := serveAppsRegistrar(t)

	token, err := mod.ProvisionApp(astral.NewContext(nil), nil, nil)
	if err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}
	if token == nil || token.Identity.IsZero() || token.Identity.IsEqual(mod.node.Identity()) {
		t.Fatalf("ProvisionApp answered %v; want a token for a freshly minted app", token)
	}

	id, err := mod.AuthenticateToken(string(token.Token))
	if err != nil || !id.IsEqual(token.Identity) {
		t.Fatalf("the token authenticates as %v (%v); want %v", id, err, token.Identity)
	}
}
