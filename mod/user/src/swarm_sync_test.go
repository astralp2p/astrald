package user

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"github.com/astralp2p/astrald/mod/user/src/swarmsync"
)

// swarmPeer is the SwarmState of a peer as its follow and read ops serve it
// to this node. A follow sends the IDs of the entries, then the end of the
// snapshot, and stays open until the test cuts it or the follower ends it.
type swarmPeer struct {
	identity *astral.Identity
	ids      []*astral.ObjectID
	byID     map[astral.ObjectID]astral.Object
	// opened receives once for each follow the peer serves.
	opened chan struct{}
	// cut ends the open follow with the error sent.
	cut chan error

	mu sync.Mutex
	// refusal, when set, ends each follow before its first ID.
	refusal error
	reads   map[astral.ObjectID]int
}

func newSwarmPeer(t *testing.T, identity *astral.Identity, entries ...astral.Object) *swarmPeer {
	t.Helper()
	p := &swarmPeer{
		identity: identity,
		byID:     map[astral.ObjectID]astral.Object{},
		opened:   make(chan struct{}, 32),
		cut:      make(chan error),
		reads:    map[astral.ObjectID]int{},
	}
	for _, obj := range entries {
		id := mustID(t, obj)
		p.ids = append(p.ids, id)
		p.byID[*id] = obj
	}
	return p
}

func (p *swarmPeer) refuse(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refusal = err
}

func (p *swarmPeer) follow(ctx *astral.Context) (<-chan *user.SwarmStateRef, *error) {
	p.mu.Lock()
	refusal := p.refusal
	p.mu.Unlock()
	p.opened <- struct{}{}

	out, end := make(chan *user.SwarmStateRef), new(error)
	go func() {
		defer close(out)
		*end = p.stream(ctx, out, refusal)
	}()
	return out, end
}

// stream sends the snapshot to out and returns the error the follow ends with.
func (p *swarmPeer) stream(ctx *astral.Context, out chan<- *user.SwarmStateRef, refusal error) error {
	if refusal != nil {
		return refusal
	}
	for _, id := range p.ids {
		ref := &user.SwarmStateRef{ID: id, Kind: astral.String8(p.byID[*id].ObjectType())}
		if err := sig.Send(ctx, out, ref); err != nil {
			return err
		}
	}
	if err := sig.Send(ctx, out, (*user.SwarmStateRef)(nil)); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-p.cut:
		return err
	}
}

func (p *swarmPeer) read(_ *astral.Context, ref *user.SwarmStateRef) (astral.Object, error) {
	p.mu.Lock()
	p.reads[*ref.ID]++
	p.mu.Unlock()
	if obj, ok := p.byID[*ref.ID]; ok {
		return obj, nil
	}
	return nil, errors.New("not found")
}

func (p *swarmPeer) readsOf(id *astral.ObjectID) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reads[*id]
}

// requireOpened waits for the next follow the peer serves.
func (p *swarmPeer) requireOpened(t *testing.T) {
	t.Helper()
	select {
	case <-p.opened:
	case <-time.After(effectTimeout):
		t.Fatalf("no follow of %v opened", p.identity)
	}
}

// requireNotOpened fails on a follow the peer serves within absenceWindow.
func (p *swarmPeer) requireNotOpened(t *testing.T) {
	t.Helper()
	select {
	case <-p.opened:
		t.Fatalf("a follow of %v opened; want none", p.identity)
	case <-time.After(absenceWindow):
	}
}

// cutStream ends the open follow of the peer with err.
func (p *swarmPeer) cutStream(t *testing.T, err error) {
	t.Helper()
	select {
	case p.cut <- err:
	case <-time.After(effectTimeout):
		t.Fatalf("no follow of %v is open", p.identity)
	}
}

// swarmSyncFixture is a claimed store fixture that knows no member, whose module
// is ready and follows the test's peers over their swarmPeer, on a clock the
// test steps. now stands still, so a peer the Puller backs off stays backed
// off.
type swarmSyncFixture struct {
	*storeFixture
	links *linkNodes
	clock *stepClock

	mu    sync.Mutex
	peers map[string]*swarmPeer
}

func newSwarmSyncFixture(t *testing.T) *swarmSyncFixture {
	t.Helper()
	f := &swarmSyncFixture{
		storeFixture: newStoreFixture(t, true),
		links:        newLinkNodes(),
		clock:        newStepClock(),
		peers:        map[string]*swarmPeer{},
	}
	f.mod.Nodes = f.links
	// why: a member joined event also pulls the alias, which routes user.info.
	f.mod.node = &aliasNode{id: f.nodeID, answer: &user.Info{}}
	f.mod.after = f.clock.after
	f.mod.now = func() time.Time { return time.Unix(0, 0) }
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	f.mod.swarmFilesChanged = sig.New()
	f.setStore(f.mod.swarmState)
	return f
}

// setStore makes store the SwarmState of the module, with a Puller that
// reaches the test's peers.
func (f *swarmSyncFixture) setStore(store *swarmstate.Store) {
	f.mod.swarmState = store
	f.mod.swarmPuller = f.mod.newSwarmPuller(store)
	f.mod.swarmPuller.Follow = func(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
		return f.peer(peer).follow(ctx)
	}
	f.mod.swarmPuller.Read = func(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
		return f.peer(peer).read(ctx, ref)
	}
}

// linkedPeer returns a new peer linked to this node that serves entries.
func (f *swarmSyncFixture) linkedPeer(t *testing.T, entries ...astral.Object) *swarmPeer {
	t.Helper()
	return f.addPeer(newSwarmPeer(t, astral.GenerateIdentity(), entries...))
}

// addPeer links p to this node.
func (f *swarmSyncFixture) addPeer(p *swarmPeer) *swarmPeer {
	f.mu.Lock()
	f.peers[p.identity.String()] = p
	f.mu.Unlock()
	f.links.setLinked(p.identity, true)
	return p
}

func (f *swarmSyncFixture) peer(id *astral.Identity) *swarmPeer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peers[id.String()]
}

// receiveEvent delivers data to the module as a local event.
func (f *swarmSyncFixture) receiveEvent(t *testing.T, data astral.Object) {
	t.Helper()
	drop := &recordingDrop{sender: f.nodeID, object: &events.Event{ID: astral.NewNonce(), Data: data}}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
}

func (f *swarmSyncFixture) linkUp(t *testing.T, p *swarmPeer) {
	t.Helper()
	f.links.setLinked(p.identity, true)
	f.receiveEvent(t, &nodes.LinkCreatedEvent{RemoteIdentity: p.identity, LinkCount: 1})
}

// requireStored waits until the store holds each ID.
func (f *swarmSyncFixture) requireStored(t *testing.T, ids ...*astral.ObjectID) {
	t.Helper()
	deadline := time.Now().Add(effectTimeout)
	for _, id := range ids {
		for !f.mod.swarmState.Has(id) {
			if time.Now().After(deadline) {
				t.Fatalf("the store does not hold %v", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// requireNoWait fails on a backoff wait the module starts within absenceWindow.
func (f *swarmSyncFixture) requireNoWait(t *testing.T) {
	t.Helper()
	select {
	case d := <-f.clock.waits:
		t.Fatalf("started a wait of %v; want none", d)
	case <-time.After(absenceWindow):
	}
}

// ban puts a ban of id by the user into SwarmState and the ban set.
func (f *swarmSyncFixture) ban(t *testing.T, id *astral.Identity) {
	t.Helper()
	f.seedBan(id)
}

// fullFiles refuses every write, as the VFS over its quota does.
type fullFiles struct {
	*memFiles
}

func (fullFiles) Write(*astral.Context, string, []byte) (*astral.ObjectID, error) {
	return nil, swarmstate.ErrFull
}

// TestSelfChangeCallsRescanPeerCallsPull: a change of this node indexes the
// files written outside Add; a change of a peer pulls from the peer and
// rescans nothing.
func TestSelfChangeCallsRescanPeerCallsPull(t *testing.T) {
	f := newSwarmSyncFixture(t)
	written := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))
	pulled := nodeContract(f.userID, astral.GenerateIdentity())
	p := f.linkedPeer(t, pulled)

	go f.mod.rescanSwarmState(f.mod.ctx)
	f.mod.swarmChanged(f.nodeID)
	f.clock.wait(t)
	f.clock.step(t)
	f.requireStored(t, written)

	writtenLater := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))
	f.mod.swarmChanged(p.identity)
	p.requireOpened(t)
	f.requireStored(t, mustID(t, pulled))
	if f.mod.swarmState.Has(writtenLater) {
		t.Fatal("a change of a peer rescanned the files of this node")
	}
}

// TestSwarmChangedRunsOneSyncPerPeer: reports while a follow of a peer is open
// open no second follow; they fold into one rerun once the follow ends.
func TestSwarmChangedRunsOneSyncPerPeer(t *testing.T) {
	f := newSwarmSyncFixture(t)
	p := f.linkedPeer(t)

	f.mod.swarmChanged(p.identity)
	p.requireOpened(t)
	for range 3 {
		f.mod.swarmChanged(p.identity)
	}
	p.requireNotOpened(t)

	// note: a full store ends a follow for good, so only the rerun opens one.
	p.refuse(swarmstate.ErrFull)
	p.cutStream(t, swarmstate.ErrFull)
	p.requireOpened(t)
	p.requireNotOpened(t)
}

// TestFollowsEveryLinkedNonBannedPeer: a link-up and a member join follow a
// linked peer, a member or not; a banned or unlinked peer is not followed.
func TestFollowsEveryLinkedNonBannedPeer(t *testing.T) {
	f := newSwarmSyncFixture(t)
	member, stranger, joined := f.linkedPeer(t), f.linkedPeer(t), f.linkedPeer(t)
	f.seedMember(nodeContract(f.userID, member.identity))
	banned, unlinked := f.linkedPeer(t), f.linkedPeer(t)
	f.ban(t, banned.identity)
	f.links.setLinked(unlinked.identity, false)

	f.linkUp(t, member)
	f.linkUp(t, stranger)
	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: joined.identity})
	f.mod.swarmChanged(banned.identity)
	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: unlinked.identity})

	for _, p := range []*swarmPeer{member, stranger, joined} {
		p.requireOpened(t)
	}
	for _, p := range []*swarmPeer{banned, unlinked} {
		p.requireNotOpened(t)
	}
}

// TestLinkCreatedTriggersSwarmChangedOnly: every new link to a member, not only
// the first, follows the member's SwarmState and starts nothing else: it
// pushes no contract or expulsion.
func TestLinkCreatedTriggersSwarmChangedOnly(t *testing.T) {
	for _, linkCount := range []int{1, 2, 3} {
		f := newSwarmSyncFixture(t)
		pusher := &recordingPusher{}
		f.mod.Deps.Objects = pusher
		member := f.linkedPeer(t)
		f.seedMember(nodeContract(f.userID, member.identity))

		drop := localLinkEvent(f.receiverFixture, member.identity, linkCount)
		if err := f.mod.ReceiveObject(drop); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}

		member.requireOpened(t)
		time.Sleep(absenceWindow)
		if targets := pusher.pushed(); len(targets) != 0 {
			t.Fatalf("LinkCount %d pushed to %v; want no push", linkCount, targets)
		}
		if a := drop.accepted(); len(a) != 0 {
			t.Fatalf("LinkCount %d: Accept calls %v; want none", linkCount, a)
		}
	}
}

// TestNewlyClaimedNodeBootstrapsFromLinkedPeerKnowingNoMember: a node whose
// only knowledge is its claim follows the first peer it links to, and admits
// the peer's membership, another member and an app the peer hosts.
func TestNewlyClaimedNodeBootstrapsFromLinkedPeerKnowingNoMember(t *testing.T) {
	f := newSwarmSyncFixture(t)
	if swarm := f.mod.LocalSwarm(); len(swarm) != 0 {
		t.Fatalf("the fixture knows the members %v; want none", swarm)
	}
	peerID := astral.GenerateIdentity()
	// why first: the app rests on the membership of its host, so the pull
	// holds it as not yet until the membership arrives.
	app := hostedAppContract(peerID, astral.GenerateIdentity())
	p := f.addPeer(newSwarmPeer(t, peerID, app, nodeContract(f.userID, peerID), nodeContract(f.userID, astral.GenerateIdentity())))

	f.linkUp(t, p)

	p.requireOpened(t)
	f.requireStored(t, p.ids...)
}

// TestFollowReopensWithBackoffAfterLinkDrop: a follow cut while its peer stays
// linked reopens after a backoff that doubles up to swarmRetryMax; a follow
// cut with the last link waits for the next link-up.
func TestFollowReopensWithBackoffAfterLinkDrop(t *testing.T) {
	f := newSwarmSyncFixture(t)
	p := f.linkedPeer(t)
	f.linkUp(t, p)
	p.requireOpened(t)

	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, time.Minute, time.Minute} {
		p.cutStream(t, io.ErrUnexpectedEOF)
		if got := f.clock.wait(t); got != want {
			t.Fatalf("waited %v before the reopen; want %v", got, want)
		}
		p.requireNotOpened(t)
		f.clock.step(t)
		p.requireOpened(t)
	}

	f.links.setLinked(p.identity, false)
	p.cutStream(t, io.ErrUnexpectedEOF)
	f.requireNoWait(t)
	p.requireNotOpened(t)

	f.linkUp(t, p)
	p.requireOpened(t)
}

// TestPeerThatKeepsRefusingFollowIsLeftUntilNextLinkUp: a linked node this node
// does not hold as a member, and that refuses each follow, is asked again after
// each wait up to swarmRefusedMax; then the next link-up asks it again.
func TestPeerThatKeepsRefusingFollowIsLeftUntilNextLinkUp(t *testing.T) {
	f := newSwarmSyncFixture(t)
	p := f.linkedPeer(t)
	// note: a decoded refusal is a new value with the text of auth.ErrNotPermitted.
	p.refuse(astral.NewError(auth.ErrNotPermitted.Error()))

	f.linkUp(t, p)
	p.requireOpened(t)
	for want := swarmRetryFirst; want <= swarmRefusedMax; want = nextSwarmRetry(want) {
		if got := f.clock.wait(t); got != want {
			t.Fatalf("waited %v before the reopen; want %v", got, want)
		}
		f.clock.step(t)
		p.requireOpened(t)
	}
	f.requireNoWait(t)
	p.requireNotOpened(t)

	f.linkUp(t, p)
	p.requireOpened(t)
}

// TestMemberThatRefusesFollowIsRetriedWithBackoff: a member refuses until it
// learns the membership of this node, so its refusal reopens the follow after
// the backoff, as a cut stream does.
func TestMemberThatRefusesFollowIsRetriedWithBackoff(t *testing.T) {
	f := newSwarmSyncFixture(t)
	p := f.linkedPeer(t)
	f.seedMember(nodeContract(f.userID, p.identity))
	p.refuse(astral.NewError(auth.ErrNotPermitted.Error()))

	f.linkUp(t, p)
	p.requireOpened(t)
	if got := f.clock.wait(t); got != swarmRetryFirst {
		t.Fatalf("waited %v before the reopen; want %v", got, swarmRetryFirst)
	}
	p.refuse(nil)
	f.clock.step(t)
	p.requireOpened(t)
}

// TestPeerThatRejectsFollowIsRetriedWithBackoff: a rejected follow reopens
// after the backoff, as a cut stream does, whatever the code: the router
// rejects a next hop it cannot reach and a remote timeout too.
func TestPeerThatRejectsFollowIsRetriedWithBackoff(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"default", astral.NewErrRejected(astral.DefaultRejectCode)},
		{"unavailable", astral.NewErrRejected(astral.CodeUnavailable)},
		{"timeout", astral.NewErrRejected(astral.CodeTimeout)},
		{"no route", astral.NewErrRouteNotFound()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSwarmSyncFixture(t)
			p := f.linkedPeer(t)
			p.refuse(c.err)

			f.linkUp(t, p)
			p.requireOpened(t)
			if got := f.clock.wait(t); got != swarmRetryFirst {
				t.Fatalf("waited %v before the reopen; want %v", got, swarmRetryFirst)
			}
			p.refuse(nil)
			f.clock.step(t)
			p.requireOpened(t)
		})
	}
}

// TestClaimFollowsPeerLinkedBeforeIt: a peer linked while this node had no
// user is followed once the node is claimed, with no link-up or member join.
func TestClaimFollowsPeerLinkedBeforeIt(t *testing.T) {
	f := newSwarmSyncFixture(t)
	active := f.mod.ActiveContract()
	if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
		t.Fatalf("clear the active contract: %v", err)
	}
	p := f.linkedPeer(t, nodeContract(f.userID, astral.GenerateIdentity()))
	f.linkUp(t, p)
	p.requireNotOpened(t)

	if err := setActive(f.mod, f.userID, active); err != nil {
		t.Fatalf("set the active contract: %v", err)
	}
	f.mod.onActiveContractChanged(active)

	p.requireOpened(t)
	f.requireStored(t, p.ids...)
}

// TestLinkClosePrunesOnlyUnlinkedPeers: a link close drops its peer from
// linkedPeers only once no link to the peer remains, also when the close of
// an old link arrives after the link-up of a new one.
func TestLinkClosePrunesOnlyUnlinkedPeers(t *testing.T) {
	f := newSwarmSyncFixture(t)
	p := f.linkedPeer(t)
	f.linkUp(t, p)
	closed := &nodes.LinkClosedEvent{RemoteIdentity: p.identity, LinkCount: 0}

	f.receiveEvent(t, closed)
	if _, ok := f.mod.linkedPeers.Get(p.identity.String()); !ok {
		t.Error("dropped a peer that is still linked")
	}

	f.links.setLinked(p.identity, false)
	f.receiveEvent(t, closed)
	if _, ok := f.mod.linkedPeers.Get(p.identity.String()); ok {
		t.Error("kept a peer that has no link")
	}
}

// TestStoreFullDoesNotBusyLoopThePeer: a full store stops the follow; a
// link-up within the Puller's backoff of the peer waits out the backoff and
// opens no follow and reads nothing.
func TestStoreFullDoesNotBusyLoopThePeer(t *testing.T) {
	f := newSwarmSyncFixture(t)
	f.setStore(f.mod.newSwarmState(fullFiles{newMemFiles()}))
	entry := nodeContract(f.userID, astral.GenerateIdentity())
	p := f.linkedPeer(t, entry)

	f.linkUp(t, p)
	p.requireOpened(t)
	f.requireNoWait(t)
	p.requireNotOpened(t)
	if n := p.readsOf(mustID(t, entry)); n != 1 {
		t.Fatalf("the entry was read %v times; want 1", n)
	}

	f.linkUp(t, p)
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		if got := f.clock.wait(t); got != want {
			t.Fatalf("waited %v; want %v", got, want)
		}
		f.clock.step(t)
	}
	p.requireNotOpened(t)
	if n := p.readsOf(mustID(t, entry)); n != 1 {
		t.Fatalf("the entry was read %v times; want 1", n)
	}
}

// TestNotYetEntriesRetriedOnlyWhenHeadMoves: an entry refused as not yet is
// not fetched again by a reopened follow until the set grows.
func TestNotYetEntriesRetriedOnlyWhenHeadMoves(t *testing.T) {
	f := newSwarmSyncFixture(t)
	host := astral.GenerateIdentity()
	app := hostedAppContract(host, astral.GenerateIdentity())
	appID := mustID(t, app)
	p := f.linkedPeer(t, app)
	f.linkUp(t, p)
	p.requireOpened(t)

	p.cutStream(t, io.ErrUnexpectedEOF)
	f.clock.wait(t)
	f.clock.step(t)
	p.requireOpened(t)
	// why the wait: the follow waits out its backoff only once its pull has
	// returned, so every read of the reopened follow is counted.
	p.cutStream(t, io.ErrUnexpectedEOF)
	f.clock.wait(t)
	if n := p.readsOf(appID); n != 1 {
		t.Fatalf("with the set unchanged the entry was read %v times; want 1", n)
	}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, host)); err != nil {
		t.Fatalf("add the membership of the host: %v", err)
	}
	f.clock.step(t)
	p.requireOpened(t)
	f.requireStored(t, appID)
	if n := p.readsOf(appID); n != 2 {
		t.Fatalf("after the set grew the entry was read %v times; want 2", n)
	}
}

// TestPullErrorMarksStoreRefusals: the store's NotYet and Reject reach the
// Puller as its own errors, and a full store passes unchanged.
func TestPullErrorMarksStoreRefusals(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{swarmstate.ErrNotYet, swarmsync.ErrNotYet},
		{swarmstate.ErrRejected, swarmsync.ErrRejected},
		{swarmstate.ErrFull, swarmstate.ErrFull},
	}
	for _, c := range cases {
		if got := pullError(c.err); !errors.Is(got, c.want) || !errors.Is(got, c.err) {
			t.Errorf("pullError(%v) = %v; want it to wrap %v", c.err, got, c.want)
		}
	}
	if err := pullError(nil); err != nil {
		t.Errorf("pullError(nil) = %v; want nil", err)
	}
}

// TestFollowBackoffResetsAfterHealthyFollow: the end of a follow that stayed
// open longer than swarmRetryMax reopens after swarmRetryFirst, and the
// backoff doubles from there again.
func TestFollowBackoffResetsAfterHealthyFollow(t *testing.T) {
	f := newSwarmSyncFixture(t)
	var elapsed atomic.Int64
	f.mod.now = func() time.Time { return time.Unix(0, elapsed.Load()) }
	p := f.linkedPeer(t)
	f.linkUp(t, p)
	p.requireOpened(t)

	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		p.cutStream(t, io.ErrUnexpectedEOF)
		if got := f.clock.wait(t); got != want {
			t.Fatalf("waited %v before the reopen; want %v", got, want)
		}
		f.clock.step(t)
		p.requireOpened(t)
	}

	elapsed.Add(int64(swarmRetryMax + time.Second))
	p.cutStream(t, io.ErrUnexpectedEOF)
	if got := f.clock.wait(t); got != swarmRetryFirst {
		t.Fatalf("after a healthy follow waited %v before the reopen; want %v", got, swarmRetryFirst)
	}
	f.clock.step(t)
	p.requireOpened(t)

	p.cutStream(t, io.ErrUnexpectedEOF)
	if got := f.clock.wait(t); got != 2*swarmRetryFirst {
		t.Fatalf("after a short follow waited %v before the reopen; want %v", got, 2*swarmRetryFirst)
	}
}

// passClock is a clock on which every wait ends at once. waits records them.
type passClock struct {
	mu    sync.Mutex
	waits []time.Duration
}

func (c *passClock) after(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, d)
	fired := make(chan time.Time, 1)
	fired <- time.Time{}
	return fired
}

func (c *passClock) count(d time.Duration) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.waits {
		if w == d {
			n++
		}
	}
	return n
}

// TestEachWatchRetryRescans: while no watch opens, each retry waits the swarm
// retry backoff and rescans the files. A lost watch starts the backoff anew.
func TestEachWatchRetryRescans(t *testing.T) {
	f := newSwarmSyncFixture(t)
	clock := &passClock{}
	f.mod.after = clock.after
	opens, fail := make(chan struct{}), make(chan error)
	f.mod.watchSwarmFiles = func(*astral.Context, func()) error {
		opens <- struct{}{}
		return <-fail
	}
	go f.mod.rescanSwarmState(f.mod.ctx)
	go f.mod.watchSwarmState(f.mod.ctx)

	<-opens
	for _, delay := range []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second} {
		written := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))
		fail <- errors.New("test: no watch opens")
		<-opens
		f.requireStored(t, written)
		if n := clock.count(delay); n != 0 {
			t.Fatalf("waited %v %v times before the watch failed again; want 0", delay, n)
		}
	}
	if n := clock.count(4 * time.Second); n != 1 {
		t.Fatalf("the third retry waited 4 s %v times; want 1", n)
	}

	fail <- errSwarmWatchLost
	<-opens
	if n := clock.count(8 * time.Second); n != 0 {
		t.Fatal("the retry after a lost watch waited 8 s; want the backoff to start anew")
	}
}

// TestWatchEndsWithContext: the end of the context ends the watch and opens no
// new one.
func TestWatchEndsWithContext(t *testing.T) {
	f := newSwarmSyncFixture(t)
	ctx, cancel := f.mod.ctx.WithCancel()
	opened := make(chan struct{}, 2)
	f.mod.watchSwarmFiles = func(ctx *astral.Context, _ func()) error {
		opened <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.mod.watchSwarmState(ctx)
	}()

	<-opened
	cancel()
	requireDone(t, done)
	if len(opened) != 0 {
		t.Fatal("the watch reopened after its context ended")
	}
}

// listCounter counts the listings of the files, one per rescan.
type listCounter struct {
	*memFiles
	lists atomic.Int32
}

func (f *listCounter) List(ctx *astral.Context) ([]string, error) {
	f.lists.Add(1)
	return f.memFiles.List(ctx)
}

// TestBurstSharesOneRescanPerSecond: the reports of a burst share the rescan
// after one wait, and the reports during that wait share one more after another.
func TestBurstSharesOneRescanPerSecond(t *testing.T) {
	f := newSwarmSyncFixture(t)
	files := &listCounter{memFiles: f.files}
	f.setStore(f.mod.newSwarmState(files))
	go f.mod.rescanSwarmState(f.mod.ctx)

	f.mod.swarmChanged(f.nodeID)
	for want := range int32(2) {
		if d := f.clock.wait(t); d != time.Second {
			t.Fatalf("waited %v before the rescan; want 1s", d)
		}
		if n := files.lists.Load(); n != want {
			t.Fatalf("listed the files %v times before the wait ended; want %v", n, want)
		}
		if want == 0 {
			for range 20 {
				f.mod.swarmChanged(f.nodeID)
			}
		}
		f.clock.step(t)
	}
	f.requireNoWait(t)
	if n := files.lists.Load(); n != 2 {
		t.Fatalf("listed the files %v times; want 2", n)
	}
}

// refusingFiles refuses every write while refuse is set.
type refusingFiles struct {
	*memFiles
	refuse atomic.Bool
}

func (f *refusingFiles) Write(ctx *astral.Context, name string, data []byte) (*astral.ObjectID, error) {
	if f.refuse.Load() {
		return nil, swarmstate.ErrFull
	}
	return f.memFiles.Write(ctx, name, data)
}

// newRefusedWriteBack returns a fixture whose rescan cannot write back a removed
// file, after the first rescan, with the files and the name of the file.
func newRefusedWriteBack(t *testing.T) (*swarmSyncFixture, *refusingFiles, string) {
	t.Helper()
	f := newSwarmSyncFixture(t)
	files := &refusingFiles{memFiles: f.files}
	f.setStore(f.mod.newSwarmState(files))
	entry := nodeContract(f.userID, astral.GenerateIdentity())
	id, err := f.mod.swarmState.Add(f.mod.ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	name := swarmstate.Name(*id, entry)
	f.files.remove(name)
	files.refuse.Store(true)

	go f.mod.rescanSwarmState(f.mod.ctx)
	f.mod.swarmChanged(f.nodeID)
	f.stepWait(t, swarmRescanWait)
	return f, files, name
}

// stepWait requires that the next wait is want, and ends it.
func (f *swarmSyncFixture) stepWait(t *testing.T, want time.Duration) {
	t.Helper()
	if d := f.clock.wait(t); d != want {
		t.Fatalf("waited %v; want %v", d, want)
	}
	f.clock.step(t)
}

// TestFailedWriteBackIsRetried: a write-back that fails runs again after the
// swarm retry backoff without a new report, until it succeeds.
func TestFailedWriteBackIsRetried(t *testing.T) {
	f, files, name := newRefusedWriteBack(t)

	for _, retry := range []time.Duration{time.Second, 2 * time.Second} {
		f.stepWait(t, retry)
		f.stepWait(t, swarmRescanWait)
	}
	// why after the wait started: the rescan before it still needs the refusal.
	if d := f.clock.wait(t); d != 4*time.Second {
		t.Fatalf("waited %v for the third retry; want 4s", d)
	}
	files.refuse.Store(false)
	f.clock.step(t)
	f.stepWait(t, swarmRescanWait)
	f.requireNoWait(t)
	if _, err := f.files.Read(f.mod.ctx, name); err != nil {
		t.Fatalf("the removed file is not back: %v", err)
	}
}

// TestFailingFileDelaysNoOtherFile: a report ends the wait for the retry of a
// file that keeps failing, so another file is indexed after swarmRescanWait.
func TestFailingFileDelaysNoOtherFile(t *testing.T) {
	f, _, _ := newRefusedWriteBack(t)
	if d := f.clock.wait(t); d != swarmRetryFirst {
		t.Fatalf("waited %v for the retry; want %v", d, swarmRetryFirst)
	}

	written := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))
	f.mod.swarmChanged(f.nodeID)
	f.stepWait(t, swarmRescanWait)
	f.requireStored(t, written)
}

// TestPullerSizeCapIsTheStoreCap: the Puller fetches every entry the store
// admits by its size, and none the store refuses by it.
// why here: mod/user imports both packages, and neither imports the other.
func TestPullerSizeCapIsTheStoreCap(t *testing.T) {
	if swarmsync.MaxSize != swarmstate.MaxEntrySize {
		t.Fatalf("swarmsync.MaxSize = %v; want swarmstate.MaxEntrySize %v", swarmsync.MaxSize, swarmstate.MaxEntrySize)
	}
}

// TestDecodeEntry: the bytes of an entry decode when their ObjectID is the ID
// of the ref; other bytes, and bytes past the entry, are no entry, and bytes
// of a type with no blueprint are rejected.
func TestDecodeEntry(t *testing.T) {
	entry := astral.NewString8("entry")
	data, err := astral.EncodeBytes(entry, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	refFor := func(b []byte) *user.SwarmStateRef {
		id, err := astral.Resolve(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return &user.SwarmStateRef{ID: id, Kind: astral.String8(entry.ObjectType())}
	}

	if obj, err := decodeEntry(refFor(data), data); err != nil || !mustID(t, obj).IsEqual(refFor(data).ID) {
		t.Fatalf("decode the entry = %v, %v; want the entry", obj, err)
	}

	other := refFor([]byte("other"))
	if _, err := decodeEntry(other, data); err == nil || errors.Is(err, swarmsync.ErrRejected) {
		t.Errorf("decode bytes under another ID = %v; want an error that is no rejection", err)
	}

	padded := append(slices.Clone(data), 0)
	if _, err := decodeEntry(refFor(padded), padded); err == nil || errors.Is(err, swarmsync.ErrRejected) {
		t.Errorf("decode bytes past the entry = %v; want an error that is no rejection", err)
	}

	unknown, err := astral.EncodeBytes(astral.NewUnparsedObject("test.no_blueprint", []byte{1}), astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeEntry(refFor(unknown), unknown); !errors.Is(err, swarmsync.ErrRejected) {
		t.Errorf("decode a type with no blueprint = %v; want %v", err, swarmsync.ErrRejected)
	}
}
