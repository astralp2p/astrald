package user_test

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestSwarmStateSurvivesRestart checks that a claimed node rebuilds the
// entries of its SwarmState, and their count, after a restart.
func TestSwarmStateSurvivesRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	userID := n.Bootstrap("").Identity
	store := swarmStoreOf(t, n)
	nodetest.WaitFor(t, "the claim in the swarm state", func() bool { return store.Head() == claimEntries })

	id, err := store.Add(ctx, membershipFrom(t, ctx, n, userID))
	if err != nil {
		t.Fatalf("Add a membership: %v", err)
	}
	want := sortedIDs(store)

	n.Restart()
	store = swarmStoreOf(t, n)

	if got := sortedIDs(store); !slices.Equal(got, want) {
		t.Errorf("entries after a restart = %v, want %v", got, want)
	}
	if head := store.Head(); head != claimEntries+1 {
		t.Errorf("Head after a restart = %v, want %v", head, claimEntries+1)
	}
	obj, ok := store.Get(id)
	if !ok {
		t.Fatalf("Get %v after a restart found nothing", id)
	}
	if got, err := astral.ResolveObjectID(obj); err != nil || *got != *id {
		t.Errorf("Get %v after a restart returned %v, %v", id, got, err)
	}
}

// membershipFrom returns a membership of a new node that userID issues. The
// node n holds the key of userID after its claim and signs as the issuer.
func membershipFrom(t *testing.T, ctx *astral.Context, n *nodetest.Node, userID *astral.Identity) *auth.SignedContract {
	t.Helper()

	key := secp256k1.New()
	c, err := user.NewMembership(userID, secp256k1.Identity(secp256k1.PublicKey(key)), nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sc := &auth.SignedContract{Contract: c}
	if _, err := n.Modules().Find("auth").(authmod.Module).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	if sc.SubjectSig, err = secp256k1sig.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the member: %v", err)
	}
	return sc
}

// swarmStoreOf waits until the user module of n runs and returns its
// SwarmState.
func swarmStoreOf(t *testing.T, n *nodetest.Node) *swarmstate.Store {
	t.Helper()

	mod := n.Modules().Find("user").(*usersrc.Module)
	select {
	case <-mod.Ready():
	case <-time.After(nodetest.Timeout):
		t.Fatal("the user module did not run")
	}
	return mod.SwarmStoreForTest()
}

func sortedIDs(store *swarmstate.Store) []string {
	var ids []string
	for _, id := range usersrc.SwarmIDsForTest(store) {
		ids = append(ids, id.String())
	}
	slices.Sort(ids)
	return ids
}
