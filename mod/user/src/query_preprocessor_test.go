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
// the query carries no relay.
func TestPreprocessQueryOnAnUnclaimedNodeLeavesTheQuery(t *testing.T) {
	f := newReceiverFixture(t, nil)
	f.mod.Deps.Nodes = &linkedNodes{}

	q := queryPreprocessorRun(t, f.mod, f.nodeID, astral.GenerateIdentity())

	if v, ok := q.Extra.Get(nodes.ExtraRelayVia); ok {
		t.Errorf("query carries relays %v; want none", v)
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
	// note: a node of the local user is no relay for another user.
	stageMembers(t, f.mod, nodeContract(userID, f.nodeID), nodeContract(otherUser, x), nodeContract(otherUser, y))

	got := queryPreprocessorRelays(t, queryPreprocessorRun(t, f.mod, f.nodeID, otherUser))

	// note: the order follows the swarm state iteration, so only membership is asserted.
	if len(got) != 2 || !slicesContainsIdentity(got, x) || !slicesContainsIdentity(got, y) {
		t.Fatalf("relays are %v; want exactly %v and %v", got, x, y)
	}
}
