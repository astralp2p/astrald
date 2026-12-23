package user

import (
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// opNode is a node whose every query is answered by one router, as the node it
// queries would.
type opNode struct {
	astral.Node
	id *astral.Identity
	op astral.Router
}

func (n *opNode) Identity() *astral.Identity { return n.id }

func (n *opNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	return n.op.RouteQuery(ctx, q, w)
}

type routerFunc func(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error)

func (f routerFunc) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	return f(ctx, q, w)
}

// answerWith answers every query by running fn on the accepted channel.
func answerWith(fn func(ch *channel.Channel)) astral.Router {
	return routerFunc(func(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
		return query.Accept(q, w, func(conn astral.Conn) {
			ch := channel.New(conn)
			defer ch.Close()
			fn(ch)
		})
	})
}

// objectPeersFixture is a claimed module on a fake node whose swarm is {self, a, b}.
// Each query the module routes reaches the router of its target.
type objectPeersFixture struct {
	mod  *Module
	self *astral.Identity
	a, b *astral.Identity

	mu      sync.Mutex
	routers map[string]astral.Router
	targets []*astral.Identity
}

// newObjectPeersFixture builds the swarm. A peer without a router rejects its queries.
func newObjectPeersFixture(t *testing.T) *objectPeersFixture {
	t.Helper()

	userID := astral.GenerateIdentity()
	receiver := newReceiverFixture(t, userID)
	receiver.auth.seed(nodeContract(userID, receiver.nodeID))

	f := &objectPeersFixture{
		mod:     receiver.mod,
		self:    receiver.nodeID,
		a:       receiver.addSibling(),
		b:       receiver.addSibling(),
		routers: map[string]astral.Router{},
	}
	f.mod.node = &opNode{id: f.self, op: routerFunc(f.route)}
	return f
}

// answer makes peer answer every query with fn.
func (f *objectPeersFixture) answer(peer *astral.Identity, fn func(ch *channel.Channel)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routers[peer.String()] = answerWith(fn)
}

func (f *objectPeersFixture) route(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	f.mu.Lock()
	f.targets = append(f.targets, q.Target)
	router, ok := f.routers[q.Target.String()]
	f.mu.Unlock()

	if !ok {
		return query.Reject()
	}
	return router.RouteQuery(ctx, q, w)
}

// queried returns the target of every routed query.
func (f *objectPeersFixture) queried() []*astral.Identity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*astral.Identity(nil), f.targets...)
}

// requireQueriedPeers fails unless exactly a and b were queried, once each.
func (f *objectPeersFixture) requireQueriedPeers(t *testing.T) {
	t.Helper()

	got := f.queried()
	if len(got) != 2 || !slicesContainsIdentity(got, f.a) || !slicesContainsIdentity(got, f.b) {
		t.Fatalf("queried %v; want exactly the peers %v and %v", got, f.a, f.b)
	}
	if slicesContainsIdentity(got, f.self) {
		t.Fatalf("queried this node %v; want only its peers", f.self)
	}
}

// objectPeersNetworkCtx is a context that serves the network zone, bounded by effectTimeout.
func objectPeersNetworkCtx(t *testing.T) *astral.Context {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithZone(astral.ZoneNetwork).WithTimeout(effectTimeout)
	t.Cleanup(cancel)
	return ctx
}

// objectPeersDrain reads ch until it closes and fails when it stays open past ctx.
func objectPeersDrain[T any](t *testing.T, ctx *astral.Context, ch <-chan T) []T {
	t.Helper()

	var got []T
	for {
		select {
		case v, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, v)
		case <-ctx.Done():
			t.Fatalf("channel still open after %v; got %d values", effectTimeout, len(got))
		}
	}
}

// objectPeersID is the id of a fresh object.
func objectPeersID(t *testing.T) *astral.ObjectID {
	t.Helper()

	id, err := astral.ResolveObjectID(astral.NewError(astral.GenerateIdentity().String()))
	if err != nil {
		t.Fatalf("resolve object id: %v", err)
	}
	return id
}

// TestPeerObjectQueriesOutsideTheNetworkZone: find, search and describe serve the
// network zone alone; any other context returns ErrZoneExcluded and no channel.
func TestPeerObjectQueriesOutsideTheNetworkZone(t *testing.T) {
	f := newObjectPeersFixture(t)
	// note: astral.ZoneDefault includes the network zone (astral-go astral/zone.go).
	ctx := astral.NewContext(nil).ExcludeZone(astral.ZoneNetwork)
	id := objectPeersID(t)

	if ch, err := f.mod.FindObject(ctx, id); !errors.Is(err, astral.ErrZoneExcluded) || ch != nil {
		t.Errorf("FindObject returned %v, %v; want nil, ErrZoneExcluded", ch, err)
	}
	if ch, err := f.mod.SearchObject(ctx, objects.SearchQuery{Query: "x"}); !errors.Is(err, astral.ErrZoneExcluded) || ch != nil {
		t.Errorf("SearchObject returned %v, %v; want nil, ErrZoneExcluded", ch, err)
	}
	if ch, err := f.mod.DescribeObject(ctx, id); !errors.Is(err, astral.ErrZoneExcluded) || ch != nil {
		t.Errorf("DescribeObject returned %v, %v; want nil, ErrZoneExcluded", ch, err)
	}
	if got := f.queried(); len(got) != 0 {
		t.Errorf("queried %v; want no query", got)
	}
}

// TestFindObjectStreamsThePeersThatHoldTheObject: every peer other than this node
// is asked, and only the peer that answers true is streamed.
func TestFindObjectStreamsThePeersThatHoldTheObject(t *testing.T) {
	f := newObjectPeersFixture(t)
	f.answer(f.a, func(ch *channel.Channel) {
		has := astral.Bool(true)
		ch.Send(&has)
	})
	f.answer(f.b, func(ch *channel.Channel) {
		has := astral.Bool(false)
		ch.Send(&has)
	})
	ctx := objectPeersNetworkCtx(t)

	found, err := f.mod.FindObject(ctx, objectPeersID(t))
	if err != nil {
		t.Fatalf("FindObject: %v", err)
	}

	got := objectPeersDrain(t, ctx, found)
	if len(got) != 1 || !got[0].IsEqual(f.a) {
		t.Fatalf("FindObject streamed %v; want exactly %v", got, f.a)
	}
	f.requireQueriedPeers(t)
}

// TestFindObjectSkipsAPeerThatFails: an error answer and a rejected query each
// stream nothing for that peer, and the channel still closes.
func TestFindObjectSkipsAPeerThatFails(t *testing.T) {
	f := newObjectPeersFixture(t)
	f.answer(f.a, func(ch *channel.Channel) {
		ch.Send(astral.NewError("boom"))
	})
	// note: b has no router, so its query is rejected.
	// note: the objects client never returns true with an error (channel.Expect breaks on the first object), so the error branch differs from a false answer only in its log line.
	ctx := objectPeersNetworkCtx(t)

	found, err := f.mod.FindObject(ctx, objectPeersID(t))
	if err != nil {
		t.Fatalf("FindObject: %v", err)
	}

	if got := objectPeersDrain(t, ctx, found); len(got) != 0 {
		t.Fatalf("FindObject streamed %v; want nothing", got)
	}
	f.requireQueriedPeers(t)
}

// TestPeerObjectQueriesOnAnUnclaimedNode: without an active contract the swarm is
// empty, so each channel closes with no values and no query is routed.
func TestPeerObjectQueriesOnAnUnclaimedNode(t *testing.T) {
	f := newObjectPeersFixture(t)
	if err := f.mod.config.ActiveContract.Set(nil, nil); err != nil {
		t.Fatalf("clear active contract: %v", err)
	}
	ctx := objectPeersNetworkCtx(t)
	id := objectPeersID(t)

	found, err := f.mod.FindObject(ctx, id)
	if err != nil {
		t.Fatalf("FindObject: %v", err)
	}
	if got := objectPeersDrain(t, ctx, found); len(got) != 0 {
		t.Errorf("FindObject streamed %v; want nothing", got)
	}

	results, err := f.mod.SearchObject(ctx, objects.SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}
	if got := objectPeersDrain(t, ctx, results); len(got) != 0 {
		t.Errorf("SearchObject streamed %v; want nothing", got)
	}

	descriptors, err := f.mod.DescribeObject(ctx, id)
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}
	if got := objectPeersDrain(t, ctx, descriptors); len(got) != 0 {
		t.Errorf("DescribeObject streamed %v; want nothing", got)
	}

	if got := f.queried(); len(got) != 0 {
		t.Errorf("queried %v; want no query", got)
	}
}

// TestSearchObjectMergesThePeersResults: each peer's results are streamed, and
// the channel closes once every peer ends its stream.
func TestSearchObjectMergesThePeersResults(t *testing.T) {
	f := newObjectPeersFixture(t)
	idA, idB := objectPeersID(t), objectPeersID(t)
	f.answer(f.a, func(ch *channel.Channel) {
		ch.Send(&objects.SearchResult{SourceID: f.a, ObjectID: idA})
		ch.Send(&astral.EOS{})
	})
	f.answer(f.b, func(ch *channel.Channel) {
		ch.Send(&objects.SearchResult{SourceID: f.b, ObjectID: idB})
		ch.Send(&astral.EOS{})
	})
	ctx := objectPeersNetworkCtx(t)

	results, err := f.mod.SearchObject(ctx, objects.SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}

	got := objectPeersDrain(t, ctx, results)
	if len(got) != 2 {
		t.Fatalf("SearchObject streamed %d results; want 2", len(got))
	}
	want := map[string]*astral.ObjectID{f.a.String(): idA, f.b.String(): idB}
	for _, r := range got {
		id, ok := want[r.SourceID.String()]
		if !ok || !r.ObjectID.IsEqual(id) {
			t.Fatalf("SearchObject streamed %v from %v; want %v", r.ObjectID, r.SourceID, id)
		}
		delete(want, r.SourceID.String())
	}
	f.requireQueriedPeers(t)
}

// TestSearchObjectSkipsAPeerThatFails: an error answer and a rejected query each
// stream nothing for that peer, and the channel still closes.
func TestSearchObjectSkipsAPeerThatFails(t *testing.T) {
	f := newObjectPeersFixture(t)
	f.answer(f.a, func(ch *channel.Channel) {
		ch.Send(astral.NewError("boom"))
	})
	// note: b has no router, so its query is rejected.
	ctx := objectPeersNetworkCtx(t)

	results, err := f.mod.SearchObject(ctx, objects.SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}

	if got := objectPeersDrain(t, ctx, results); len(got) != 0 {
		t.Fatalf("SearchObject streamed %v; want nothing", got)
	}
	f.requireQueriedPeers(t)
}

// TestSearchObjectClosesWhenTheContextEnds: the context ends while each peer
// goroutine is blocked delivering a result nobody reads; then the channel closes.
func TestSearchObjectClosesWhenTheContextEnds(t *testing.T) {
	f := newObjectPeersFixture(t)
	id := objectPeersID(t)
	sent := make(chan struct{}, 2)
	stream := func(ch *channel.Channel) {
		ch.Send(&objects.SearchResult{SourceID: f.a, ObjectID: id})
		ch.Send(&objects.SearchResult{SourceID: f.a, ObjectID: id})
		// why: the conn is an io.Pipe, so the second send returns only after the asker
		// handed the first result to the peer goroutine, which then blocks on the unread channel.
		sent <- struct{}{}
		// note: the peer keeps its stream open until the asker closes the query.
		ch.Receive()
	}
	f.answer(f.a, stream)
	f.answer(f.b, stream)

	ctx, cancel := objectPeersNetworkCtx(t).WithCancel()
	defer cancel()
	results, err := f.mod.SearchObject(ctx, objects.SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}

	deadline := objectPeersNetworkCtx(t)
	for range 2 {
		select {
		case <-sent:
		case <-deadline.Done():
			t.Fatal("a peer did not send its result")
		}
	}
	cancel()

	// note: the drain may still receive a result that races the cancel; only the close is asserted.
	objectPeersDrain(t, deadline, results)
}

// TestDescribeObjectMergesThePeersDescriptors: each peer's descriptors are
// streamed, and the channel closes once every peer ends its stream.
func TestDescribeObjectMergesThePeersDescriptors(t *testing.T) {
	f := newObjectPeersFixture(t)
	id := objectPeersID(t)
	describe := func(peer *astral.Identity) func(ch *channel.Channel) {
		return func(ch *channel.Channel) {
			data := astral.String8(peer.String())
			ch.Send(&objects.Descriptor{SourceID: peer, ObjectID: id, Data: &data})
			ch.Send(&astral.EOS{})
		}
	}
	f.answer(f.a, describe(f.a))
	f.answer(f.b, describe(f.b))
	ctx := objectPeersNetworkCtx(t)

	descriptors, err := f.mod.DescribeObject(ctx, id)
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	got := objectPeersDrain(t, ctx, descriptors)
	if len(got) != 2 {
		t.Fatalf("DescribeObject streamed %d descriptors; want 2", len(got))
	}
	var sources []*astral.Identity
	for _, d := range got {
		if !d.ObjectID.IsEqual(id) {
			t.Fatalf("DescribeObject streamed a descriptor of %v; want %v", d.ObjectID, id)
		}
		sources = append(sources, d.SourceID)
	}
	if !slicesContainsIdentity(sources, f.a) || !slicesContainsIdentity(sources, f.b) {
		t.Fatalf("DescribeObject streamed descriptors from %v; want %v and %v", sources, f.a, f.b)
	}
	f.requireQueriedPeers(t)
}

// TestDescribeObjectSkipsAPeerThatFails: an error answer and a rejected query each
// stream nothing for that peer, and the channel still closes.
func TestDescribeObjectSkipsAPeerThatFails(t *testing.T) {
	f := newObjectPeersFixture(t)
	f.answer(f.a, func(ch *channel.Channel) {
		ch.Send(astral.NewError("boom"))
	})
	// note: b has no router, so its query is rejected.
	ctx := objectPeersNetworkCtx(t)

	descriptors, err := f.mod.DescribeObject(ctx, objectPeersID(t))
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	if got := objectPeersDrain(t, ctx, descriptors); len(got) != 0 {
		t.Fatalf("DescribeObject streamed %v; want nothing", got)
	}
	f.requireQueriedPeers(t)
}

// TestDescribeObjectClosesWhenTheContextEnds: the context ends while each peer
// goroutine is blocked delivering a descriptor nobody reads; then the channel closes.
func TestDescribeObjectClosesWhenTheContextEnds(t *testing.T) {
	f := newObjectPeersFixture(t)
	id := objectPeersID(t)
	sent := make(chan struct{}, 2)
	stream := func(ch *channel.Channel) {
		data := astral.String8("x")
		ch.Send(&objects.Descriptor{SourceID: f.a, ObjectID: id, Data: &data})
		ch.Send(&objects.Descriptor{SourceID: f.a, ObjectID: id, Data: &data})
		// why: the conn is an io.Pipe, so the second send returns only after the asker
		// handed the first descriptor to the peer goroutine, which then blocks on the unread channel.
		sent <- struct{}{}
		// note: the peer keeps its stream open until the asker closes the query.
		ch.Receive()
	}
	f.answer(f.a, stream)
	f.answer(f.b, stream)

	ctx, cancel := objectPeersNetworkCtx(t).WithCancel()
	defer cancel()
	descriptors, err := f.mod.DescribeObject(ctx, id)
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	deadline := objectPeersNetworkCtx(t)
	for range 2 {
		select {
		case <-sent:
		case <-deadline.Done():
			t.Fatal("a peer did not send its descriptor")
		}
	}
	cancel()

	// note: the drain may still receive a descriptor that races the cancel; only the close is asserted.
	objectPeersDrain(t, deadline, descriptors)
}
