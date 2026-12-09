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
	dirmod "github.com/astralp2p/astrald/mod/dir"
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
	settleAdoption(t, owner, fresh)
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
	settleAdoption(t, owner, fresh)

	app := provisionApp(t, owner)
	if !holdsRelayFor(swarmStoreOf(t, owner), app) {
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

// settleAdoption waits until the swarm states of owner and of each fresh node
// hold the same memberships, one per node, and the work user.adopt starts on
// owner and each fresh node has run its course: the owner pushes the
// membership and syncs with the fresh node, and the fresh node, once it holds
// the owner's membership, syncs back.
//
// why: a node test that ends while a sync or a pushed-contract pull still runs
// stops the nodes under it, and the pull, which leaves through
// astrald.Default(), can reach the node of the next test while that one starts
// (see the fixme in core/nodetest).
// why the aliases: the alias pull is the last step of a sync whose effect a
// test can see; it follows the push of the active contract, which starts the
// receiver's pull of the subject's endpoints.
// why the links: a sync also runs on each LinkCreatedEvent between members.
// note: a side that syncs twice, from user.adopt and from the link, shows the
// alias after the first sync; the wait does not see the second.
func settleAdoption(t *testing.T, owner *nodetest.Node, fresh ...*nodetest.Node) {
	t.Helper()

	ownerStore := swarmStoreOf(t, owner)
	freshStores := make([]*swarmstate.Store, len(fresh))
	for i, n := range fresh {
		freshStores[i] = swarmStoreOf(t, n)
	}
	nodetest.WaitFor(t, "every swarm state holds the same memberships, one per node", func() bool {
		want := membershipIDs(ownerStore)
		for _, store := range freshStores {
			if !slices.Equal(membershipIDs(store), want) {
				return false
			}
		}
		return len(want) == 1+len(fresh)
	})
	for _, n := range fresh {
		nodetest.WaitFor(t, "the owner and a fresh node link and each holds the alias of the other", func() bool {
			return owner.IsLinked(n.Identity()) && n.IsLinked(owner.Identity()) &&
				holdsAlias(owner, n.Identity()) && holdsAlias(n, owner.Identity())
		})
	}
}

// holdsAlias reports whether n holds an alias for id.
func holdsAlias(n *nodetest.Node, id *astral.Identity) bool {
	alias, err := n.Modules().Find("dir").(dirmod.Module).GetAlias(id)
	return err == nil && alias != ""
}

// provisionApp registers an app on n as apphost.register does and returns
// its identity.
func provisionApp(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil, nil, false)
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
