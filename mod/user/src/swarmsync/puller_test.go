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
	errFull  = errors.New("store full")
	errQuota = errors.New("vfs quota exceeded")
)

// entry returns the n-th test entry; distinct n give distinct IDs.
func entry(n int) astral.Object {
	s := astral.String8(fmt.Sprintf("entry %d", n))
	return &s
}

// entries returns the test entries from first up to, not including, last.
func entries(first, last int) (objs []astral.Object) {
	for n := first; n < last; n++ {
		objs = append(objs, entry(n))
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

// refOf returns the ref a peer lists for obj: its kind and its ID.
func refOf(t *testing.T, obj astral.Object) *user.SwarmStateRef {
	t.Helper()
	id := idOf(t, obj)
	return &user.SwarmStateRef{Kind: obj.ObjectType(), ID: &id}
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

// remotePeer serves its snapshot over Follow and its entries over Read, by
// their refs, and records what it is asked. With stream set, Follow returns stream instead.
type remotePeer struct {
	identity *astral.Identity
	order    []*user.SwarmStateRef
	objs     map[astral.ObjectID]astral.Object
	stream   chan *user.SwarmStateRef
	// endErr is the error the snapshot stream ends with.
	endErr error
	// serve replaces the lookup of the asked entries in objs.
	serve func(refs []*user.SwarmStateRef, got func(astral.Object))

	mu        sync.Mutex
	follows   int
	followCtx *astral.Context
	reads     [][]*user.SwarmStateRef
}

func newRemotePeer(t *testing.T, objs ...astral.Object) *remotePeer {
	t.Helper()
	r := &remotePeer{identity: astral.GenerateIdentity(), objs: map[astral.ObjectID]astral.Object{}}
	for _, obj := range objs {
		id := idOf(t, obj)
		r.order = append(r.order, refOf(t, obj))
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
	for _, ref := range r.order {
		ch <- ref
	}
	ch <- nil
	close(ch)
	endErr := r.endErr
	return ch, &endErr
}

func (r *remotePeer) read(ctx *astral.Context, refs []*user.SwarmStateRef, got func(astral.Object)) error {
	r.mu.Lock()
	r.reads = append(r.reads, slices.Clone(refs))
	r.mu.Unlock()

	if r.serve != nil {
		r.serve(refs, got)
		return nil
	}
	for _, ref := range refs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// note: a ref of another kind names another file, so it reads nothing.
		if obj, ok := r.objs[*ref.ID]; ok && obj.ObjectType() == ref.Kind {
			got(obj)
		}
	}
	return nil
}

// asked returns how many times a Read asked for id.
func (r *remotePeer) asked(id astral.ObjectID) (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, batch := range r.reads {
		for _, a := range batch {
			if *a.ID == id {
				n++
			}
		}
	}
	return n
}

// readSizes returns the number of IDs each Read asked for.
func (r *remotePeer) readSizes() (sizes []int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, batch := range r.reads {
		sizes = append(sizes, len(batch))
	}
	return sizes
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
		Read: func(ctx *astral.Context, peer *astral.Identity, refs []*user.SwarmStateRef, got func(astral.Object)) error {
			return find(peer).read(ctx, refs, got)
		},
		Now: clock.now,
	}
}

func newContext(t *testing.T) *astral.Context {
	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	t.Cleanup(cancel)
	return ctx
}

func TestPullFetchesOnlyMissingInBatchesOf64(t *testing.T) {
	objs := entries(0, 130)
	set := newLocalSet()
	set.put(t, objs[:10]...)
	peer := newRemotePeer(t, objs...)
	oversize := &astral.ObjectID{Size: MaxSize + 1, Hash: [32]byte{1}}
	peer.order = append(peer.order, &user.SwarmStateRef{Kind: entry(0).ObjectType(), ID: oversize})

	if err := newPuller(set, newStepClock(), peer).Pull(newContext(t), peer.identity); err != nil {
		t.Fatal(err)
	}

	if got := peer.readSizes(); !slices.Equal(got, []int{64, 56}) {
		t.Fatalf("Read batch sizes = %v; want [64 56]", got)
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

func TestPullRetriesNotYetAfterEachBatch(t *testing.T) {
	early, anchor, last := entry(0), entry(1), entry(2)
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
	// why: early opens batch 1, anchor opens batch 2, last is batch 3.
	objs := []astral.Object{early}
	objs = append(objs, entries(100, 163)...)
	objs = append(objs, anchor)
	objs = append(objs, entries(200, 263)...)
	objs = append(objs, last)
	peer := newRemotePeer(t, objs...)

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
		t.Fatal("the not-yet entry was not added before batch 3; want it retried after batch 2")
	}
}

func TestPullDoesNotRefetchRejectedID(t *testing.T) {
	bad := entry(0)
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
	set.put(t, entry(1))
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

// TestPullRejectsAnUnparsedEntryOnce: a Read hands an entry of a type with no
// blueprint here unparsed; the Puller computes its ID, which is the ID of the
// ref, Add rejects it, and no later pull from any peer asks for it again,
// even after Head moves.
func TestPullRejectsAnUnparsedEntryOnce(t *testing.T) {
	unparsed := astral.NewUnparsedObject("test.no_blueprint", []byte("an entry no node reads"))
	id := idOf(t, unparsed)
	set := newLocalSet()
	set.refuse = func(got astral.ObjectID) error {
		if got == id {
			return fmt.Errorf("blueprint not found: %w", ErrRejected)
		}
		return nil
	}
	first, second := newRemotePeer(t, unparsed), newRemotePeer(t, unparsed)
	p := newPuller(set, newStepClock(), first, second)
	ctx := newContext(t)

	if err := p.Pull(ctx, first.identity); err != nil {
		t.Fatal(err)
	}
	if n := set.addsOf(id); n != 1 {
		t.Fatalf("the unparsed entry was added %v times; want 1", n)
	}
	set.put(t, entry(1))
	for _, peer := range []*remotePeer{first, second} {
		if err := p.Pull(ctx, peer.identity); err != nil {
			t.Fatal(err)
		}
	}

	if n := first.asked(id) + second.asked(id); n != 1 {
		t.Fatalf("the unparsed entry was asked %v times; want 1", n)
	}
}

func TestPullRecomputesIDAndDropsUnrequested(t *testing.T) {
	asked, swapped := entry(0), entry(1)
	stray, forged := entry(2), entry(3)
	set := newLocalSet()
	peer := newRemotePeer(t, asked, swapped)
	peer.serve = func(_ []*user.SwarmStateRef, got func(astral.Object)) {
		got(stray)
		got(asked)
		got(asked)
		got(forged) // in place of swapped
	}

	if err := newPuller(set, newStepClock(), peer).Pull(newContext(t), peer.identity); err != nil {
		t.Fatal(err)
	}

	if want := []astral.ObjectID{idOf(t, asked)}; !slices.Equal(set.adds, want) {
		t.Fatalf("added %v; want only the asked entry once, %v", set.adds, want)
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
	early, live := entry(0), entry(1)
	set := newLocalSet()
	peer := newRemotePeer(t, early, live)
	liveID := idOf(t, live)
	peer.stream = make(chan *user.SwarmStateRef, 3)
	peer.stream <- refOf(t, early)
	peer.stream <- nil
	peer.stream <- refOf(t, live)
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
	obj := entry(0)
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
	if got := full.readSizes(); len(got) != 1 || len(set.adds) != 1 {
		t.Fatalf("after a full store: %v Reads and %v Adds; want the pull to stop at the first Add", len(got), len(set.adds))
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
	orphan := entry(0)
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

	set.put(t, entry(1))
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
	// batches moves Head and retries the held orphans.
	peer := newRemotePeer(t, append(slices.Clone(orphans), entries(4*maxPending, 4*maxPending+10*Batch)...)...)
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
	if n, limit := len(set.adds), len(peer.order)+maxPending*len(peer.readSizes()); n > limit {
		t.Fatalf("Add ran %v times; want at most %v, one per entry plus %v per Read", n, limit, maxPending)
	}

	anchor()
	set.put(t, entry(-1))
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

	set.put(t, entry(-1))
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
	anchorEntry := entry(-2)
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
	for _, ref := range peer.order {
		peer.stream <- ref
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
	if n := len(refusing.readSizes()); n != 0 {
		t.Fatalf("a refused stream led to %v reads; want none", n)
	}
}
