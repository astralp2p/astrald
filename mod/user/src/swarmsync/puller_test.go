package swarmsync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// testTimeout bounds every wait of a test for an effect.
const testTimeout = 5 * time.Second

var (
	errFull     = errors.New("store full")
	errQuota    = errors.New("vfs quota exceeded")
	errNotFound = errors.New("not found")
)

// testEntry returns the n-th test entry; distinct n give distinct IDs.
func testEntry(n int) astral.Object {
	s := astral.String8(fmt.Sprintf("entry %d", n))
	return &s
}

// entries returns the test entries from first up to, not including, last.
func entries(first, last int) (objs []astral.Object) {
	for n := first; n < last; n++ {
		objs = append(objs, testEntry(n))
	}
	return objs
}

func idOf(t *testing.T, obj astral.Object) astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return *id
}

// localSet is the local set. Add stores an entry unless refuse returns an
// error for it; refuse runs under mu and may read held.
type localSet struct {
	mu     sync.Mutex
	held   map[astral.ObjectID]bool
	adds   []astral.ObjectID
	refuse func(id astral.ObjectID) error
}

func newLocalSet() *localSet {
	return &localSet{held: map[astral.ObjectID]bool{}}
}

func (l *localSet) has(id *astral.ObjectID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held[*id]
}

func (l *localSet) add(_ *astral.Context, obj astral.Object) error {
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.adds = append(l.adds, *id)
	if l.refuse != nil {
		if err := l.refuse(*id); err != nil {
			return err
		}
	}
	l.held[*id] = true
	return nil
}

func (l *localSet) head() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return uint64(len(l.held))
}

// put stores objs as a write outside the puller does.
func (l *localSet) put(t *testing.T, objs ...astral.Object) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, obj := range objs {
		l.held[idOf(t, obj)] = true
	}
}

// addsOf returns how many times Add was called with id.
func (l *localSet) addsOf(id astral.ObjectID) (n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, a := range l.adds {
		if a == id {
			n++
		}
	}
	return n
}

// remotePeer serves its snapshot over Follow and its entries over Read, and
// records what it is asked. With stream set, Follow returns stream instead.
type remotePeer struct {
	identity *astral.Identity
	order    []*astral.ObjectID
	objs     map[astral.ObjectID]astral.Object
	stream   chan *user.SwarmStateRef
	// endErr is the error the snapshot stream ends with.
	endErr error

	mu        sync.Mutex
	follows   int
	followCtx *astral.Context
	reads     []astral.ObjectID
}

// refOf returns the ref the peer lists for id.
func (r *remotePeer) refOf(id *astral.ObjectID) *user.SwarmStateRef {
	kind := "unknown"
	if obj, ok := r.objs[*id]; ok {
		kind = obj.ObjectType()
	}
	return &user.SwarmStateRef{ID: id, Kind: astral.String8(kind)}
}

func newRemotePeer(t *testing.T, objs ...astral.Object) *remotePeer {
	t.Helper()
	r := &remotePeer{identity: astral.GenerateIdentity(), objs: map[astral.ObjectID]astral.Object{}}
	for _, obj := range objs {
		id := idOf(t, obj)
		r.order = append(r.order, &id)
		r.objs[id] = obj
	}
	return r
}

func (r *remotePeer) follow(ctx *astral.Context) (<-chan *user.SwarmStateRef, *error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.follows++
	r.followCtx = ctx
	if r.stream != nil {
		return r.stream, new(error)
	}

	ch := make(chan *user.SwarmStateRef, len(r.order)+1)
	for _, id := range r.order {
		ch <- r.refOf(id)
	}
	ch <- nil
	close(ch)
	endErr := r.endErr
	return ch, &endErr
}

func (r *remotePeer) read(ctx *astral.Context, ref *user.SwarmStateRef) (astral.Object, error) {
	r.mu.Lock()
	r.reads = append(r.reads, *ref.ID)
	r.mu.Unlock()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if obj, ok := r.objs[*ref.ID]; ok {
		return obj, nil
	}
	return nil, errNotFound
}

// asked returns how many times a Read asked for id.
func (r *remotePeer) asked(id astral.ObjectID) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.reads {
		if a == id {
			n++
		}
	}
	return n
}

// readCount returns the number of Reads.
func (r *remotePeer) readCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reads)
}

func (r *remotePeer) followCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.follows
}

// stepClock is the clock the test moves: after records each wait and ends it
// on step, and now moves only on advance.
// note: the pattern of mod/user/src/sync_fakes_test.go.
type stepClock struct {
	waits chan time.Duration
	fire  chan time.Time

	mu sync.Mutex
	t  time.Time
}

func newStepClock() *stepClock {
	return &stepClock{waits: make(chan time.Duration, 16), fire: make(chan time.Time), t: time.Unix(0, 0)}
}

func (c *stepClock) after(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.fire
}

// wait returns the next wait the caller started.
func (c *stepClock) wait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(testTimeout):
		t.Fatal("no wait started")
		return 0
	}
}

// step ends the current wait.
func (c *stepClock) step(t *testing.T) {
	t.Helper()
	select {
	case c.fire <- time.Time{}:
	case <-time.After(testTimeout):
		t.Fatal("nothing waits")
	}
}

func (c *stepClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newPuller returns a Puller over set, clock and peers.
func newPuller(set *localSet, clock *stepClock, peers ...*remotePeer) *Puller {
	find := func(identity *astral.Identity) *remotePeer {
		i := slices.IndexFunc(peers, func(r *remotePeer) bool { return r.identity.IsEqual(identity) })
		return peers[i]
	}
	return &Puller{
		Has:  set.has,
		Add:  set.add,
		Head: set.head,
		Follow: func(ctx *astral.Context, peer *astral.Identity) (<-chan *user.SwarmStateRef, *error) {
			return find(peer).follow(ctx)
		},
		Read: func(ctx *astral.Context, peer *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
			return find(peer).read(ctx, ref)
		},
		Now: clock.now,
	}
}

func newContext(t *testing.T) *astral.Context {
	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	t.Cleanup(cancel)
	return ctx
}

// TestPullFetchesOnlyMissing: the pull reads each entry the local set lacks
// once, one per Read, and none it holds or that exceeds MaxSize.
func TestPullFetchesOnlyMissing(t *testing.T) {
	objs := entries(0, 130)
	set := newLocalSet()
	set.put(t, objs[:10]...)
	peer := newRemotePeer(t, objs...)
	oversize := &astral.ObjectID{Size: MaxSize + 1, Hash: [32]byte{1}}
	peer.order = append(peer.order, oversize)

	if err := newPuller(set, newStepClock(), peer).Pull(newContext(t), peer.identity); err != nil {
		t.Fatal(err)
	}

	if n := peer.readCount(); n != 120 {
		t.Fatalf("%v Reads; want one for each of the 120 missing entries", n)
	}
	for _, obj := range objs[:10] {
		if n := peer.asked(idOf(t, obj)); n != 0 {
			t.Fatalf("an entry the local set holds was asked %v times", n)
		}
	}
	if n := peer.asked(*oversize); n != 0 {
		t.Fatalf("an entry over MaxSize was asked %v times", n)
	}
	for _, obj := range objs {
		if id := idOf(t, obj); !set.has(&id) {
			t.Fatalf("entry %v missing after the pull", obj)
		}
	}
}

// TestPullRetriesNotYetAfterEachRead: an entry refused as not yet is added
// once the Read of its anchor moves Head, before the next entry is read.
func TestPullRetriesNotYetAfterEachRead(t *testing.T) {
	early, anchor, last := testEntry(0), testEntry(1), testEntry(2)
	earlyID, anchorID, lastID := idOf(t, early), idOf(t, anchor), idOf(t, last)
	var earlyHeldAtLast bool
	set := newLocalSet()
	set.refuse = func(id astral.ObjectID) error {
		switch {
		case id == earlyID && !set.held[anchorID]:
			return fmt.Errorf("anchor missing: %w", ErrNotYet)
		case id == lastID:
			earlyHeldAtLast = set.held[earlyID]
		}
		return nil
	}
	peer := newRemotePeer(t, early, anchor, last)

	if err := newPuller(set, newStepClock(), peer).Pull(newContext(t), peer.identity); err != nil {
		t.Fatal(err)
	}

	if !set.has(&earlyID) {
		t.Fatal("the not-yet entry was not added once its anchor was")
	}
	if n := peer.asked(earlyID); n != 1 {
		t.Fatalf("the not-yet entry was asked %v times; want 1", n)
	}
	if !earlyHeldAtLast {
		t.Fatal("the not-yet entry was not added before the last entry; want it retried after its anchor")
	}
}

// TestPullSkipsAnEntryThePeerDoesNotServe: a Read that fails skips the entry,
// the rest of the snapshot is added, and the pull then ends with ErrNotRead,
// so the next pull asks again; a Read refused as ErrRejected is never asked
// again.
func TestPullSkipsAnEntryThePeerDoesNotServe(t *testing.T) {
	served, rejected := testEntry(0), testEntry(1)
	rejectedID := idOf(t, rejected)
	peer := newRemotePeer(t, served)
	missing := &astral.ObjectID{Size: 1, Hash: [32]byte{2}}
	peer.order = append([]*astral.ObjectID{missing, &rejectedID}, peer.order...)
	set := newLocalSet()
	p := newPuller(set, newStepClock(), peer)
	p.Read = func(ctx *astral.Context, peerID *astral.Identity, ref *user.SwarmStateRef) (astral.Object, error) {
		if ref.ID.IsEqual(&rejectedID) {
			peer.mu.Lock()
			peer.reads = append(peer.reads, rejectedID)
			peer.mu.Unlock()
			return nil, fmt.Errorf("no blueprint: %w", ErrRejected)
		}
		return peer.read(ctx, ref)
	}
	ctx := newContext(t)

	for range 2 {
		if err := p.Pull(ctx, peer.identity); !errors.Is(err, ErrNotRead) {
			t.Fatalf("Pull returned %v; want ErrNotRead", err)
		}
	}
	if id := idOf(t, served); !set.has(&id) {
		t.Fatal("the served entry is missing")
	}
	if n := peer.asked(*missing); n != 2 {
		t.Fatalf("the entry the peer does not serve was asked %v times; want once per pull", n)
	}
	if n := peer.asked(rejectedID); n != 1 {
		t.Fatalf("the rejected entry was asked %v times; want 1", n)
	}
}

func TestPullDoesNotRefetchRejectedID(t *testing.T) {
	bad := testEntry(0)
	badID := idOf(t, bad)
	set := newLocalSet()
	set.refuse = func(id astral.ObjectID) error {
		if id == badID {
			return fmt.Errorf("bad signature: %w", ErrRejected)
		}
		return nil
	}
	first, second := newRemotePeer(t, bad), newRemotePeer(t, bad)
	p := newPuller(set, newStepClock(), first, second)
	ctx := newContext(t)

	if err := p.Pull(ctx, first.identity); err != nil {
		t.Fatal(err)
	}
	set.put(t, testEntry(1))
	if err := p.Pull(ctx, first.identity); err != nil {
		t.Fatal(err)
	}
	if err := p.Pull(ctx, second.identity); err != nil {
		t.Fatal(err)
	}

	if n := first.asked(badID) + second.asked(badID); n != 1 {
		t.Fatalf("the rejected entry was asked %v times; want 1", n)
	}
}

func TestPollWatcherFiresAfterIntervalWithJitter(t *testing.T) {
	clock := newStepClock()
	// why a buffer of 2: a second call after one wait stays counted until the
	// check at the next wait.
	changed := make(chan struct{}, 2)
	ctx := newContext(t)
	ctx, cancel := ctx.WithCancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		Poll(ctx, clock.after, func() { changed <- struct{}{} })
	}()

	waits := map[time.Duration]bool{}
	for range 10 {
		d := clock.wait(t)
		if d < PollInterval || d >= PollInterval+PollInterval/10 {
			t.Fatalf("waited %v; want from %v up to 10 %% more", d, PollInterval)
		}
		waits[d] = true
		// note: Poll starts a wait only once changed has returned, so every
		// call of the last wait is counted here.
		if n := len(changed); n != 0 {
			t.Fatalf("changed was called %v times before the wait ended; want 0", n)
		}

		clock.step(t)
		select {
		case <-changed:
		case <-time.After(testTimeout):
			t.Fatal("changed was not called after the wait")
		}
	}
	if len(waits) < 2 {
		t.Fatal("every wait was the same; want jitter")
	}

	clock.wait(t)
	if n := len(changed); n != 0 {
		t.Fatalf("changed was called %v more times after the last wait; want once per wait", n)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("Poll did not return after ctx ended")
	}
}

func TestPullStopsOnCtx(t *testing.T) {
	early, live := testEntry(0), testEntry(1)
	set := newLocalSet()
	peer := newRemotePeer(t, early, live)
	earlyID, liveID := idOf(t, early), idOf(t, live)
	peer.stream = make(chan *user.SwarmStateRef, 3)
	peer.stream <- peer.refOf(&earlyID)
	peer.stream <- nil
	peer.stream <- peer.refOf(&liveID)
	ctx, cancel := newContext(t).WithCancel()
	result := make(chan error, 1)
	go func() { result <- newPuller(set, newStepClock(), peer).Pull(ctx, peer.identity) }()

	for deadline := time.Now().Add(testTimeout); !set.has(&liveID); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the live entry was not added")
		}
	}
	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Pull returned %v; want context.Canceled", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("Pull did not return after ctx ended")
	}
	if peer.followCtx.Err() == nil {
		t.Fatal("the peer's stream is still open")
	}
}

func TestPullDoesNotRefetchIDsRefusedForQuotaWithinInterval(t *testing.T) {
	obj := testEntry(0)
	id := idOf(t, obj)
	full := true
	set := newLocalSet()
	set.refuse = func(astral.ObjectID) error {
		if full {
			return errQuota
		}
		return nil
	}
	clock := newStepClock()
	peer := newRemotePeer(t, obj)
	p := newPuller(set, clock, peer)
	ctx := newContext(t)

	if err := p.Pull(ctx, peer.identity); !errors.Is(err, errQuota) {
		t.Fatalf("Pull returned %v; want the Add error", err)
	}
	clock.advance(PollInterval - time.Second)
	if err := p.Pull(ctx, peer.identity); !errors.Is(err, ErrBackedOff) {
		t.Fatalf("Pull within the interval returned %v; want ErrBackedOff", err)
	}
	if n := peer.asked(id); n != 1 {
		t.Fatalf("the refused entry was asked %v times within the interval; want 1", n)
	}

	set.mu.Lock()
	full = false
	set.mu.Unlock()
	clock.advance(2 * time.Second)
	if err := p.Pull(ctx, peer.identity); err != nil {
		t.Fatal(err)
	}
	if n := peer.asked(id); n != 2 || !set.has(&id) {
		t.Fatalf("after the interval the entry was asked %v times, held %v; want asked again and held", n, set.has(&id))
	}
}

func TestPullBacksOffWhenStoreIsFull(t *testing.T) {
	set := newLocalSet()
	set.refuse = func(astral.ObjectID) error { return errFull }
	clock := newStepClock()
	objs := entries(0, 130)
	full, other := newRemotePeer(t, objs...), newRemotePeer(t, objs...)
	p := newPuller(set, clock, full, other)
	ctx := newContext(t)

	if err := p.Pull(ctx, full.identity); !errors.Is(err, errFull) {
		t.Fatalf("Pull returned %v; want errFull", err)
	}
	if n := full.readCount(); n != 1 || len(set.adds) != 1 {
		t.Fatalf("after a full store: %v Reads and %v Adds; want the pull to stop at the first Add", n, len(set.adds))
	}
	if full.followCtx.Err() == nil {
		t.Fatal("the peer's stream is still open after the pull stopped")
	}

	clock.advance(PollInterval - time.Second)
	if err := p.Pull(ctx, full.identity); !errors.Is(err, ErrBackedOff) {
		t.Fatalf("Pull within the interval returned %v; want ErrBackedOff", err)
	}
	if n := full.followCount(); n != 1 {
		t.Fatalf("the backed-off peer was followed %v times; want 1", n)
	}
	if err := p.Pull(ctx, other.identity); !errors.Is(err, errFull) {
		t.Fatalf("Pull from another peer returned %v; want errFull, not a backoff", err)
	}
}

func TestNotYetEntryRetriedOnlyWhenHeadMoves(t *testing.T) {
	orphan := testEntry(0)
	orphanID := idOf(t, orphan)
	set := newLocalSet()
	set.refuse = func(id astral.ObjectID) error {
		if id == orphanID {
			return fmt.Errorf("anchor missing: %w", ErrNotYet)
		}
		return nil
	}
	peer := newRemotePeer(t, orphan)
	p := newPuller(set, newStepClock(), peer)
	ctx := newContext(t)

	for range 2 {
		if err := p.Pull(ctx, peer.identity); err != nil {
			t.Fatal(err)
		}
	}
	if n := peer.asked(orphanID); n != 1 {
		t.Fatalf("with Head unchanged the not-yet entry was asked %v times; want 1", n)
	}

	set.put(t, testEntry(1))
	if err := p.Pull(ctx, peer.identity); err != nil {
		t.Fatal(err)
	}
	if n := peer.asked(orphanID); n != 2 {
		t.Fatalf("after Head moved the not-yet entry was asked %v times; want 2", n)
	}
}

// refuseAsNotYet makes set refuse objs as not yet until anchor is called.
func refuseAsNotYet(t *testing.T, set *localSet, objs []astral.Object) (anchor func()) {
	t.Helper()
	orphans := map[astral.ObjectID]bool{}
	for _, obj := range objs {
		orphans[idOf(t, obj)] = true
	}
	anchored := false
	set.refuse = func(id astral.ObjectID) error {
		if orphans[id] && !anchored {
			return fmt.Errorf("anchor missing: %w", ErrNotYet)
		}
		return nil
	}
	return func() {
		set.mu.Lock()
		defer set.mu.Unlock()
		anchored = true
	}
}

func TestPullHoldsAtMostMaxPendingNotYetEntries(t *testing.T) {
	orphans := entries(0, 4*maxPending)
	set := newLocalSet()
	anchor := refuseAsNotYet(t, set, orphans)
	// why: the anchored entries come after every orphan, so each of their
	// Reads moves Head and retries the held orphans.
	peer := newRemotePeer(t, append(slices.Clone(orphans), entries(4*maxPending, 4*maxPending+64)...)...)
	p := newPuller(set, newStepClock(), peer)
	ctx := newContext(t)

	if err := p.Pull(ctx, peer.identity); err != nil {
		t.Fatal(err)
	}

	retried := 0
	for _, obj := range orphans {
		if set.addsOf(idOf(t, obj)) > 1 {
			retried++
		}
	}
	if retried > maxPending {
		t.Fatalf("%v not-yet entries were added again; want at most %v held", retried, maxPending)
	}
	if n, limit := len(set.adds), len(peer.order)+maxPending*peer.readCount(); n > limit {
		t.Fatalf("Add ran %v times; want at most %v, one per entry plus %v per Read", n, limit, maxPending)
	}

	anchor()
	set.put(t, testEntry(-1))
	if err := p.Pull(ctx, peer.identity); err != nil {
		t.Fatal(err)
	}
	for _, obj := range orphans {
		id := idOf(t, obj)
		if n := peer.asked(id); n != 2 || !set.has(&id) {
			t.Fatalf("after Head moved a not-yet entry was asked %v times, held %v; want asked twice and held", n, set.has(&id))
		}
	}
}

func TestNotYetEntryOverMaxPendingRetriedOnlyWhenHeadMoves(t *testing.T) {
	orphans := entries(0, maxPending+1)
	set := newLocalSet()
	refuseAsNotYet(t, set, orphans)
	peer := newRemotePeer(t, orphans...)
	p := newPuller(set, newStepClock(), peer)
	ctx := newContext(t)

	for range 2 {
		if err := p.Pull(ctx, peer.identity); err != nil {
			t.Fatal(err)
		}
	}
	for _, obj := range orphans {
		if n := peer.asked(idOf(t, obj)); n != 1 {
			t.Fatalf("with Head unchanged a not-yet entry was asked %v times; want 1", n)
		}
	}

	set.put(t, testEntry(-1))
	if err := p.Pull(ctx, peer.identity); err != nil {
		t.Fatal(err)
	}
	for _, obj := range orphans {
		if n := peer.asked(idOf(t, obj)); n != 2 {
			t.Fatalf("after Head moved a not-yet entry was asked %v times; want 2", n)
		}
	}
}

// TestNotYetEntryOverMaxPendingRefetchedWhileTheFollowStaysOpen: a follow
// that lists maxPending+1 entries whose anchor comes after them, then the
// anchor, and stays open, adds the entry held over the cap once the anchor is
// in, before the stream ends.
func TestNotYetEntryOverMaxPendingRefetchedWhileTheFollowStaysOpen(t *testing.T) {
	orphans := entries(0, maxPending+1)
	anchorEntry := testEntry(-2)
	anchorID := idOf(t, anchorEntry)
	set := newLocalSet()
	waiting := map[astral.ObjectID]bool{}
	for _, obj := range orphans {
		waiting[idOf(t, obj)] = true
	}
	set.refuse = func(id astral.ObjectID) error {
		if waiting[id] && !set.held[anchorID] {
			return fmt.Errorf("anchor missing: %w", ErrNotYet)
		}
		return nil
	}
	peer := newRemotePeer(t, append(slices.Clone(orphans), anchorEntry)...)
	peer.stream = make(chan *user.SwarmStateRef, len(peer.order)+1)
	for _, id := range peer.order {
		peer.stream <- peer.refOf(id)
	}
	peer.stream <- nil
	p := newPuller(set, newStepClock(), peer)
	ctx := newContext(t)

	done := make(chan error, 1)
	go func() { done <- p.Pull(ctx, peer.identity) }()

	over := idOf(t, orphans[maxPending])
	for deadline := time.Now().Add(testTimeout); !set.has(&over); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the entry held over the cap is not added while the follow stays open")
		}
	}
	for _, obj := range orphans {
		if id := idOf(t, obj); !set.has(&id) {
			t.Fatalf("entry %v is not added", obj)
		}
	}
	select {
	case err := <-done:
		t.Fatalf("Pull returned %v while the follow stays open", err)
	default:
	}
}

// TestPullReturnsTheErrorTheStreamEndedWith: a caller decides on a reopen by
// why the stream ended, so Pull returns that error after it has added what
// the stream listed, and a refusal sent as the only answer fetches nothing.
func TestPullReturnsTheErrorTheStreamEndedWith(t *testing.T) {
	errRefused := errors.New("not permitted")
	objs := entries(0, 3)
	set := newLocalSet()
	listing := newRemotePeer(t, objs...)
	listing.endErr = errRefused
	refusing := newRemotePeer(t)
	refusing.endErr = errRefused
	p := newPuller(set, newStepClock(), listing, refusing)
	ctx := newContext(t)

	if err := p.Pull(ctx, listing.identity); !errors.Is(err, errRefused) {
		t.Fatalf("Pull of a stream cut after its snapshot returned %v; want %v", err, errRefused)
	}
	for _, obj := range objs {
		if id := idOf(t, obj); !set.has(&id) {
			t.Fatalf("entry %v the stream listed is missing", obj)
		}
	}

	if err := p.Pull(ctx, refusing.identity); !errors.Is(err, errRefused) {
		t.Fatalf("Pull of a refused stream returned %v; want %v", err, errRefused)
	}
	if n := refusing.readCount(); n != 0 {
		t.Fatalf("a refused stream led to %v reads; want none", n)
	}
}

// TestPullEndsAtOnceOnALiveReadFailure: past the snapshot, a Read that fails
// ends the pull at once, with the follow still open.
func TestPullEndsAtOnceOnALiveReadFailure(t *testing.T) {
	peer := newRemotePeer(t)
	missing := &astral.ObjectID{Size: 1, Hash: [32]byte{3}}
	peer.stream = make(chan *user.SwarmStateRef, 2)
	peer.stream <- nil
	peer.stream <- peer.refOf(missing)

	err := newPuller(newLocalSet(), newStepClock(), peer).Pull(newContext(t), peer.identity)
	if !errors.Is(err, ErrNotRead) {
		t.Fatalf("Pull returned %v; want ErrNotRead", err)
	}
}
