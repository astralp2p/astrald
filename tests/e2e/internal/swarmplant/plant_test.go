package swarmplant_test

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

// as returns the node n as the holder of the token of caller.
func as(n *nodetest.Node, caller *astral.Identity) *swarmplant.Node {
	return &swarmplant.Node{ID: caller, Client: core.NewClientAs(n.Node, caller)}
}

// TestPlantedSceneIsAdmittedOrDroppedWhenTheNodeStarts: a node holds the
// entries planted into its files only after its first rescan, which comes
// 30 s after it starts, or after it restarts. Then its set holds
// every entry of the scene but the foreign one, whose file stays in the
// folder, and the contract of the approver the user did not expel, and not the
// contract of the one it expelled, although the set holds every entry of
// that answer.
//
// why the user token: the node holds the key of the user it is claimed for,
// and signs with it for the caller that is the user.
func TestPlantedSceneIsAdmittedOrDroppedWhenTheNodeStarts(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := n.Bootstrap("").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	scene, err := swarmplant.NewScene(ctx, as(n, userID).Signer())
	if err != nil {
		t.Fatalf("build the scene: %v", err)
	}
	node := as(n, n.Identity())
	planted, err := scene.Plant(ctx, node)
	if err != nil {
		t.Fatalf("plant the scene: %v", err)
	}
	if set, err := node.Set(ctx); err != nil || len(planted.Problems(set)) < len(planted.Kept) {
		t.Fatalf("the node holds the planted entries before its first rescan: %v, %v", planted.Problems(set), err)
	}

	n.Restart()
	node = as(n, n.Identity())
	var set map[string]astral.Object
	nodetest.WaitFor(t, "the node admits the scene", func() bool {
		set, err = node.Set(ctx)
		return err == nil && len(planted.Problems(set)) == 0
	})

	// why the wait: a contract built from the depowered answer would follow
	// its last entry, and every entry was admitted at the start.
	time.Sleep(500 * time.Millisecond)
	if set, err = node.Set(ctx); err != nil || len(planted.Problems(set)) != 0 {
		t.Errorf("the node holds a set that is not the expected one after a pause: %v, %v", planted.Problems(set), err)
	}
	files, err := node.Files(ctx)
	if err != nil {
		t.Fatalf("list the files: %v", err)
	}
	for _, id := range append([]string{planted.Foreign}, planted.Kept...) {
		if !slices.Contains(files, id) {
			t.Errorf("the folder lacks the file %v", id)
		}
	}
	if held, err := node.Held(ctx, mustID(t, planted.Foreign)); err != nil || held {
		t.Errorf("the node lists the foreign entry: %v, %v; want it not admitted", held, err)
	}
}

// TestPlantedExpiryScenePutsTwoRequestsOfOneAppInTheSet: the entries of an app
// that a throwaway member hosts are admitted when the node starts, the request
// filed 90 minutes ago among them, since a set never reads the clock to admit
// an entry.
func TestPlantedExpiryScenePutsTwoRequestsOfOneAppInTheSet(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := n.Bootstrap("").Identity
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	scene, err := swarmplant.NewExpiryScene(ctx, as(n, userID).Signer(), astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("build the scene: %v", err)
	}
	node := as(n, n.Identity())
	if err = scene.Plant(ctx, node); err != nil {
		t.Fatalf("plant the scene: %v", err)
	}

	n.Restart()
	node = as(n, n.Identity())
	for _, id := range []*astral.ObjectID{scene.Late, scene.Fresh} {
		nodetest.WaitFor(t, "the node admits the request "+id.String(), func() bool {
			held, err := node.Held(ctx, id)
			return err == nil && held
		})
	}
}

// TestNamesMatchTheNode: the scene asks for a grantable action, which an
// approver's link may pass on one hop.
func TestNamesMatchTheNode(t *testing.T) {
	if swarmplant.Read != (objects.ReadObjectAction{}).ObjectType() {
		t.Errorf("swarmplant.Read = %q; want %q", swarmplant.Read, (objects.ReadObjectAction{}).ObjectType())
	}
	if err := auth.ValidateClause(&auth.Clause{Type: swarmplant.Read}, true); err != nil {
		t.Errorf("a request refuses the clause: %v", err)
	}
	if err := auth.ValidateClause(&auth.Clause{Type: swarmplant.Read, Delegation: 1}, false); err != nil {
		t.Errorf("a contract refuses the clause at delegation 1: %v", err)
	}
}

func mustID(t *testing.T, id string) *astral.ObjectID {
	t.Helper()
	parsed, err := astral.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
