package swarmplant_test

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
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
		t.Errorf("the node answers the read of the foreign entry: %v, %v; want %q", held, err, swarmplant.NotFound)
	}
}

// TestNamesMatchTheNode: swarmplant.NotFound is what the node answers for an
// entry its set does not hold, and the scene asks for an action no request may
// ask for.
func TestNamesMatchTheNode(t *testing.T) {
	if swarmplant.NotFound != usersrc.ErrEntryNotFound.Error() {
		t.Errorf("swarmplant.NotFound = %q; want %q", swarmplant.NotFound, usersrc.ErrEntryNotFound.Error())
	}
	if swarmplant.Sudo != (auth.SudoAction{}).ObjectType() {
		t.Errorf("swarmplant.Sudo = %q; want %q", swarmplant.Sudo, (auth.SudoAction{}).ObjectType())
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
