package user_test

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestIssueMembershipAddsToStore checks that user.adopt adds the membership it
// issues to the SwarmState of the adopter before it answers.
func TestIssueMembershipAddsToStore(t *testing.T) {
	owner, fresh := runAdoptPair(t)
	userID := owner.Bootstrap("").Identity

	signed := adopt(t, owner, fresh, userID)

	id, err := astral.ResolveObjectID(signed)
	if err != nil {
		t.Fatal(err)
	}
	if !swarmStoreOf(t, owner).Has(id) {
		t.Error("the adopter's swarm state lacks the membership it issued")
	}
}

// TestLegacyAdoptedStoresConvergeAndHostMirrorsItsApp checks that a node
// adopted and synced by the legacy path holds the same memberships in its
// swarm state as its adopter, and that an app registered on the adopter by
// the legacy path enters the adopter's swarm state while its relay-for
// contract still reaches the sibling's auth index.
func TestLegacyAdoptedStoresConvergeAndHostMirrorsItsApp(t *testing.T) {
	owner, fresh := runAdoptPair(t)
	userID := owner.Bootstrap("").Identity
	adopt(t, owner, fresh, userID)
	ownerStore, freshStore := swarmStoreOf(t, owner), swarmStoreOf(t, fresh)

	nodetest.WaitFor(t, "both swarm states hold the same two memberships", func() bool {
		a, b := membershipIDs(ownerStore), membershipIDs(freshStore)
		return len(a) == 2 && slices.Equal(a, b)
	})

	app := provisionApp(t, owner)
	if !holdsRelayFor(ownerStore, app) {
		t.Error("the host's swarm state lacks the relay-for contract of its app")
	}
	nodetest.WaitFor(t, "the sibling indexes the relay-for contract of the app", func() bool {
		return indexHoldsRelayFor(t, fresh, app)
	})
}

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

// runAdoptPair runs an owner node and a fresh node that accepts every
// invitation.
func runAdoptPair(t *testing.T) (owner, fresh *nodetest.Node) {
	t.Helper()
	owner = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	fresh = nodetest.Run(t, nodetest.Config{"user": "policies:\n  swarm_invite: accept_all\n", "apphost": ""})
	return owner, fresh
}

// adopt adopts fresh into the swarm of userID through user.adopt on owner and
// returns the membership.
func adopt(t *testing.T, owner, fresh *nodetest.Node, userID *astral.Identity) *auth.SignedContract {
	t.Helper()
	owner.AddEndpoint(fresh)

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	signed, err := owner.User(userID).Adopt(ctx, fresh.Identity().String())
	if err != nil {
		t.Fatalf("user.adopt %v: %v", fresh.Identity(), err)
	}
	return signed
}

// provisionApp registers an app on n as apphost.register does and returns
// its identity.
func provisionApp(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil, nil)
	if err != nil {
		t.Fatalf("provision an app: %v", err)
	}
	return token.Identity
}

// membershipIDs returns the sorted IDs of the memberships in store.
func membershipIDs(store *swarmstate.Store) (ids []string) {
	store.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok {
			if _, ok := user.ContractTier(sc.Contract); ok {
				ids = append(ids, id.String())
			}
		}
		return true
	})
	slices.Sort(ids)
	return ids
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
