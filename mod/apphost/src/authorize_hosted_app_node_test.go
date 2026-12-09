package apphost_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// TestBootedNodeLetsHostedAppHost: on a node wired as astrald wires it, an app
// whose node→app contract no longer carries ServeApps or UseBlueprints still
// holds both on its host, through the handlers apphost registers in
// LoadDependencies. An identity the node does not host holds neither.
func TestBootedNodeLetsHostedAppHost(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	host := n.Modules().Find(apphostmod.ModuleName).(apphostmod.Module)
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := host.ProvisionApp(ctx, nil, nil, false)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	app := token.Identity

	// why: ProvisionApp signs both actions to the app (withHostingPermits).
	// With that contract withdrawn, only the hosting handlers can allow them.
	hosting := []astral.Object{&auth.ServeAppsAction{}, &auth.UseBlueprintsAction{}}
	for _, action := range hosting {
		if _, err := authority.WithdrawContracts(n.Identity(), action); err != nil {
			t.Fatalf("withdraw the node's %v contracts: %v", action.ObjectType(), err)
		}
	}
	granted, err := authority.SignedContracts().WithIssuer(n.Identity()).WithSubject(app).WithAction(hosting...).Find(ctx)
	if err != nil || len(granted) != 0 {
		t.Fatalf("node→app contracts with a hosting action after the withdrawal: %d, %v; want none", len(granted), err)
	}

	stranger := astral.GenerateIdentity()
	for _, tc := range []struct {
		action auth.ActionObject
		want   bool
	}{
		{&auth.ServeAppsAction{Action: auth.NewAction(app)}, true},
		{&auth.UseBlueprintsAction{Action: auth.NewAction(app)}, true},
		{&auth.ServeAppsAction{Action: auth.NewAction(stranger)}, false},
		{&auth.UseBlueprintsAction{Action: auth.NewAction(stranger)}, false},
	} {
		if got := authority.Authorize(ctx, tc.action); got != tc.want {
			t.Errorf("Authorize(%v) for %v = %v; want %v", tc.action.ObjectType(), tc.action.Actor(), got, tc.want)
		}
	}
}
