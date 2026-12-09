package user

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// testPushBuffer sizes the channels of the push fakes: more than any test pushes.
const testPushBuffer = 16

var errUnreachable = errors.New("route not found")

// stepClock is a clock the test advances: each wait is recorded, and it ends
// when the test calls step.
type stepClock struct {
	waits chan time.Duration
	fire  chan time.Time
}

func newStepClock() *stepClock {
	return &stepClock{waits: make(chan time.Duration, testPushBuffer), fire: make(chan time.Time)}
}

func (c *stepClock) after(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.fire
}

// wait returns the next wait the module started.
func (c *stepClock) wait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(effectTimeout):
		t.Fatal("the module started no wait")
		return 0
	}
}

// step ends the current wait.
func (c *stepClock) step(t *testing.T) {
	t.Helper()
	select {
	case c.fire <- time.Time{}:
	case <-time.After(effectTimeout):
		t.Fatal("the module is not waiting")
	}
}

// requireDone waits for done to close.
func requireDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(effectTimeout):
		t.Fatal("the call did not return")
	}
}

// siblingPush is one push the user module made.
type siblingPush struct {
	target   *astral.Identity
	deadline time.Time
}

// deadlinePushRecorder is an objects module that records the target and deadline of every push.
type deadlinePushRecorder struct {
	objectsmod.Module
	pushed chan siblingPush
}

func (r *deadlinePushRecorder) Push(ctx *astral.Context, target *astral.Identity, _ astral.Object) error {
	deadline, _ := ctx.Deadline()
	r.pushed <- siblingPush{target: target, deadline: deadline}
	return nil
}

// linkedNodes is a nodes module that reports a link to the listed identities alone.
type linkedNodes struct {
	nodesmod.Module
	linked []*astral.Identity
}

func (n *linkedNodes) IsLinked(id *astral.Identity) bool {
	return slicesContainsIdentity(n.linked, id)
}

// pushFixture builds a claimed node whose swarm holds the given members, of
// which the linked ones have a live link.
func pushFixture(t *testing.T, members, linked []*astral.Identity) *Module {
	t.Helper()

	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()

	contracts := []*auth.SignedContract{adminNetworkMembership(userID, nodeID)}
	for _, m := range members {
		contracts = append(contracts, adminNetworkMembership(userID, m))
	}

	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.log = log.New(nodeID)
	mod.Deps.Auth = &adminNetworkContracts{contracts: contracts}
	mod.Deps.Nodes = &linkedNodes{linked: linked}

	return mod
}

// TestPushToSiblingsReachesTheLinkedSiblingsAlone: a push goes to each linked
// sibling under a deadline, and never to a member without a link.
func TestPushToSiblingsReachesTheLinkedSiblingsAlone(t *testing.T) {
	linked, unlinked := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := pushFixture(t, []*astral.Identity{unlinked, linked}, []*astral.Identity{linked})
	recorder := &deadlinePushRecorder{pushed: make(chan siblingPush, 4)}
	mod.Deps.Objects = recorder

	mod.PushToSiblings(astral.NewContext(nil), &astral.EOS{})

	select {
	case push := <-recorder.pushed:
		if !push.target.IsEqual(linked) {
			t.Fatalf("pushed to %v; want the linked sibling %v", push.target, linked)
		}
		if push.deadline.IsZero() {
			t.Fatal("the push has no deadline")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was pushed to the linked sibling")
	}

	select {
	case push := <-recorder.pushed:
		t.Fatalf("pushed a second time, to %v; want the linked sibling alone", push.target)
	case <-time.After(100 * time.Millisecond):
	}
}
