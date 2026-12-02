package user

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/nodes"
)

// queryPreprocessorRun runs PreprocessQuery on a query from caller to target and returns the query.
func queryPreprocessorRun(t *testing.T, mod *Module, caller, target *astral.Identity) *astral.InFlightQuery {
	t.Helper()

	q := astral.Launch(astral.NewQuery(caller, target, "objects.contains"))
	if err := mod.PreprocessQuery(core.NewQueryModifier(q)); err != nil {
		t.Fatalf("PreprocessQuery: %v", err)
	}
	return q
}

// queryPreprocessorRelays returns the relays PreprocessQuery added to q.
func queryPreprocessorRelays(t *testing.T, q *astral.InFlightQuery) []*astral.Identity {
	t.Helper()

	v, ok := q.Extra.Get(nodes.ExtraRelayVia)
	if !ok {
		return nil
	}
	relays, ok := v.([]*astral.Identity)
	if !ok {
		t.Fatalf("%v holds %T; want []*astral.Identity", nodes.ExtraRelayVia, v)
	}
	return relays
}

// TestPreprocessQueryOnAnUnclaimedNodeLeavesTheQuery: without an active contract
// the query carries neither a caller proof nor a relay.
func TestPreprocessQueryOnAnUnclaimedNodeLeavesTheQuery(t *testing.T) {
	f := newReceiverFixture(t, nil)
	f.mod.Deps.Nodes = &linkedNodes{}

	q := queryPreprocessorRun(t, f.mod, f.nodeID, astral.GenerateIdentity())

	if v, ok := q.Extra.Get(nodes.ExtraCallerProof); ok {
		t.Errorf("query carries caller proof %v; want none", v)
	}
	if v, ok := q.Extra.Get(nodes.ExtraRelayVia); ok {
		t.Errorf("query carries relays %v; want none", v)
	}
}

// TestPreprocessQueryAttachesTheActiveContractForTheIssuer: a query whose caller
// is the user carries the active contract as its caller proof.
func TestPreprocessQueryAttachesTheActiveContractForTheIssuer(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.mod.Deps.Nodes = &linkedNodes{}

	q := queryPreprocessorRun(t, f.mod, userID, astral.GenerateIdentity())

	got, ok := q.Extra.Get(nodes.ExtraCallerProof)
	if !ok {
		t.Fatal("query carries no caller proof; want the active contract")
	}
	if want := f.mod.ActiveContract(); got != want {
		t.Fatalf("caller proof is %v; want the active contract %v", got, want)
	}
}

// TestPreprocessQueryAttachesNoProofForAnotherCaller: a query from any caller
// other than the user carries no caller proof.
func TestPreprocessQueryAttachesNoProofForAnotherCaller(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.mod.Deps.Nodes = &linkedNodes{}

	for name, caller := range map[string]*astral.Identity{
		"this node": f.nodeID,
		"stranger":  astral.GenerateIdentity(),
	} {
		q := queryPreprocessorRun(t, f.mod, caller, astral.GenerateIdentity())
		if v, ok := q.Extra.Get(nodes.ExtraCallerProof); ok {
			t.Errorf("%s: query carries caller proof %v; want none", name, v)
		}
	}
}

// TestPreprocessQueryToTheIssuerRelaysThroughLinkedSiblings: a query to the user
// relays through each swarm member with a live link, never this node or an unlinked member.
func TestPreprocessQueryToTheIssuerRelaysThroughLinkedSiblings(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.auth.seed(nodeContract(userID, f.nodeID))
	linked, unlinked := f.addSibling(), f.addSibling()
	f.mod.Deps.Nodes = &linkedNodes{linked: []*astral.Identity{f.nodeID, linked}}

	got := queryPreprocessorRelays(t, queryPreprocessorRun(t, f.mod, f.nodeID, userID))

	if len(got) != 1 || !got[0].IsEqual(linked) {
		t.Fatalf("relays are %v; want only the linked sibling %v (unlinked %v)", got, linked, unlinked)
	}
}

// TestPreprocessQueryToAnotherUserRelaysThroughItsActiveNodes: a query to another
// user relays through every node that user's swarm-membership contracts name.
func TestPreprocessQueryToAnotherUserRelaysThroughItsActiveNodes(t *testing.T) {
	userID, otherUser := astral.GenerateIdentity(), astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.mod.Deps.Nodes = &linkedNodes{}
	x, y := astral.GenerateIdentity(), astral.GenerateIdentity()
	f.auth.seed(nodeContract(otherUser, x))
	f.auth.seed(nodeContract(otherUser, y))
	// note: a node of the local user is no relay for another user.
	f.addSibling()

	got := queryPreprocessorRelays(t, queryPreprocessorRun(t, f.mod, f.nodeID, otherUser))

	// note: the order follows the auth index query, so only membership is asserted.
	if len(got) != 2 || !slicesContainsIdentity(got, x) || !slicesContainsIdentity(got, y) {
		t.Fatalf("relays are %v; want exactly %v and %v", got, x, y)
	}
}
