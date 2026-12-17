package user

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// stallingNodes is linkNodes whose endpoint pulls of target return only a
// while after their context ends. It counts the pulls and refreshes of target
// that start once stopped is set.
type stallingNodes struct {
	*linkNodes
	target  *astral.Identity
	entered chan struct{}
	stopped atomic.Bool
	late    atomic.Int32
}

func (n *stallingNodes) note(target *astral.Identity) {
	if target.IsEqual(n.target) && n.stopped.Load() {
		n.late.Add(1)
	}
}

func (n *stallingNodes) UpdateNodeEndpoints(ctx *astral.Context, resolver, target *astral.Identity) (int, error) {
	n.note(target)
	select {
	case n.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	// why the pause: a pull that outlives the stop of the module makes its
	// next call well after the stop returned.
	time.Sleep(50 * time.Millisecond)
	return n.linkNodes.UpdateNodeEndpoints(ctx, resolver, target)
}

func (n *stallingNodes) RefreshMemberEndpoints(subject *astral.Identity) {
	n.note(subject)
	n.linkNodes.RefreshMemberEndpoints(subject)
}

// TestMemberPullsEndBeforeTheModuleStops: the endpoint pull that the joined
// event of a member starts ends before the module's stop returns, and makes no
// call to the nodes module after it.
func TestMemberPullsEndBeforeTheModuleStops(t *testing.T) {
	f := newSwarmSyncFixture(t)
	for range 2 {
		f.seedMember(nodeContract(f.userID, f.linkedPeer(t).identity))
	}
	joined := f.addUnlinkedMember()
	nodes := &stallingNodes{linkNodes: f.links, target: joined, entered: make(chan struct{}, 1)}
	f.mod.Nodes = nodes
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	f.mod.ctx = ctx

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: joined})
	select {
	case <-nodes.entered:
	case <-time.After(effectTimeout):
		t.Fatal("the joined event started no endpoint pull")
	}

	cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		f.mod.stop()
	}()
	select {
	case <-stopped:
	case <-time.After(effectTimeout):
		t.Fatal("the module did not stop")
	}
	nodes.stopped.Store(true)

	time.Sleep(absenceWindow)
	if n := nodes.late.Load(); n != 0 {
		t.Fatalf("the pull made %d calls to the nodes module after the module stopped", n)
	}
}
