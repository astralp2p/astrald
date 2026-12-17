package user_test

import (
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestAppEntersStoreOnlyWhenRegisteredOnAClaimedNode: the hosted_app contract
// of an app registered on a claimed node enters SwarmState; that of an app
// registered before the claim stays out, after the claim too (operator,
// 2026-12-16).
func TestAppEntersStoreOnlyWhenRegisteredOnAClaimedNode(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	store := swarmStoreOf(t, n)

	early := provisionApp(t, n)
	n.Bootstrap("")
	late := provisionApp(t, n)

	if holdsHostedApp(store, early) {
		t.Error("the swarm state holds the hosted_app contract of the app registered before the claim")
	}
	if !holdsHostedApp(store, late) {
		t.Error("the swarm state lacks the hosted_app contract of the app registered after the claim")
	}
}

// provisionApp registers an app on n as apphost.register does and returns
// its identity.
func provisionApp(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil, false)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	return token.Identity
}

// holdsHostedApp reports whether store holds a hosted_app contract to app.
func holdsHostedApp(store *swarmstate.Store, app *astral.Identity) (found bool) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*authapi.SignedContract)
		found = ok && sc.Subject.IsEqual(app) && len(sc.HasPermit(apphostapi.HostedAppAction{}.ObjectType())) > 0
		return !found
	})
	return found
}

// indexHoldsHostedApp reports whether the auth index of n holds a hosted_app
// contract to app.
func indexHoldsHostedApp(t *testing.T, n *nodetest.Node, app *astral.Identity) bool {
	t.Helper()
	contracts, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithSubject(app).
		WithAction(&apphostapi.HostedAppAction{}).
		Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the hosted_app contracts of %v: %v", app, err)
	}
	return len(contracts) > 0
}
