package apphost_test

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// TestBootedNodeLetsHostedAppHost: on a node wired as astrald wires it, an app
// whose node→app contract carries neither ServeApps nor UseBlueprints holds
// both on its host, through the handlers apphost registers in
// LoadDependencies. An identity the node does not host holds neither.
func TestBootedNodeLetsHostedAppHost(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	host := n.Modules().Find(apphost.ModuleName).(apphost.Module)
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := host.ProvisionApp(ctx, nil, false)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	app := token.Identity

	// why: ProvisionApp signs no permit, so only the hosting handlers can
	// allow the two actions.
	hosting := []astral.Object{&authapi.ServeAppsAction{}, &authapi.UseBlueprintsAction{}}
	granted, err := authority.SignedContracts().WithIssuer(n.Identity()).WithSubject(app).WithAction(hosting...).Find(ctx)
	if err != nil || len(granted) != 0 {
		t.Fatalf("node→app contracts with a hosting action: %d, %v; want none", len(granted), err)
	}

	stranger := astral.GenerateIdentity()
	for _, tc := range []struct {
		action authapi.ActionObject
		want   bool
	}{
		{&authapi.ServeAppsAction{Action: authapi.NewAction(app)}, true},
		{&authapi.UseBlueprintsAction{Action: authapi.NewAction(app)}, true},
		{&authapi.ServeAppsAction{Action: authapi.NewAction(stranger)}, false},
		{&authapi.UseBlueprintsAction{Action: authapi.NewAction(stranger)}, false},
	} {
		if got := authority.Authorize(ctx, tc.action); got != tc.want {
			t.Errorf("Authorize(%v) for %v = %v; want %v", tc.action.ObjectType(), tc.action.Actor(), got, tc.want)
		}
	}
}
