package user_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestAppRegisteredBeforeClaimEntersStoreAtClaim checks that the claim adds
// the relay-for contract of an app the node registered while unclaimed.
func TestAppRegisteredBeforeClaimEntersStoreAtClaim(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	store := swarmStoreOf(t, n)

	app := provisionApp(t, n)
	if holdsRelayFor(store, app) {
		t.Fatal("the unclaimed node's swarm state holds the relay-for contract of its app")
	}

	n.Bootstrap("")

	if !holdsRelayFor(store, app) {
		t.Error("the swarm state lacks the relay-for contract of the app after the claim")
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

// holdsRelayFor reports whether store holds a relay-for contract that app
// issued.
func holdsRelayFor(store *swarmstate.Store, app *astral.Identity) (found bool) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		found = ok && sc.Issuer.IsEqual(app) && len(sc.HasPermit(nodes.RelayForAction{}.ObjectType())) > 0
		return !found
	})
	return found
}

// indexHoldsRelayFor reports whether the auth index of n holds a relay-for
// contract that app issued.
func indexHoldsRelayFor(t *testing.T, n *nodetest.Node, app *astral.Identity) bool {
	t.Helper()
	contracts, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithIssuer(app).
		WithAction(&nodes.RelayForAction{}).
		Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the relay-for contracts of %v: %v", app, err)
	}
	return len(contracts) > 0
}
