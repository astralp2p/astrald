package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// reactorFunc adapts a function to usermod.SwarmReactor.
type reactorFunc func(ctx *astral.Context, v usermod.SwarmView) ([]astral.Object, error)

func (f reactorFunc) React(ctx *astral.Context, v usermod.SwarmView) ([]astral.Object, error) {
	return f(ctx, v)
}

// fakeView is a usermod.SwarmView over a list of entries that expels no one.
type fakeView struct {
	entries []astral.Object
}

func (v *fakeView) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	for _, obj := range v.entries {
		id, _ := astral.ResolveObjectID(obj)
		if !fn(id, obj) {
			return
		}
	}
}

func (v *fakeView) Get(id *astral.ObjectID) (astral.Object, bool) {
	var found astral.Object
	v.Each(func(eid *astral.ObjectID, obj astral.Object) bool {
		if eid.IsEqual(id) {
			found = obj
		}
		return found == nil
	})
	return found, found != nil
}

func (v *fakeView) Expelled(*astral.Identity) bool { return false }

// addedTo returns an add that resolves the ID of each entry, as the store
// does, sends the entry to ch and adds it nowhere.
func addedTo(ch chan<- astral.Object) addEntryFunc {
	return func(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
		id, err := astral.ResolveObjectID(obj)
		ch <- obj
		return id, err
	}
}

// noObserver is an observer of the reactor loop that arms no wake.
func noObserver(time.Time) time.Time { return time.Time{} }

// startReactors runs r over view, with no observer, until the returned stop
// or the end of the test.
func startReactors(t *testing.T, r *swarmReactors, view usermod.SwarmView, add addEntryFunc) (stop func()) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.run(ctx, view, bareStore().Window, add, noObserver)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func recvWithin[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
	panic("unreachable")
}

// passIDs returns a reactor that sends the IDs of the view to ch on each pass.
func passIDs(ch chan<- []string) usermod.SwarmReactor {
	return reactorFunc(func(_ *astral.Context, v usermod.SwarmView) ([]astral.Object, error) {
		var ids []string
		v.Each(func(id *astral.ObjectID, _ astral.Object) bool {
			ids = append(ids, id.String())
			return true
		})
		ch <- ids
		return nil, nil
	})
}

// startModuleReactors attaches r to the module of f and runs its reactor
// loop over the store of f until the end of the test. The member events of
// the loop's observer go to a recorder.
func startModuleReactors(t *testing.T, f *storeFixture, r usermod.SwarmReactor) {
	t.Helper()
	f.mod.Events = &eventRecorder{}
	f.mod.reactors = newSwarmReactors(f.mod.log, time.Now, time.After)
	f.mod.AddSwarmReactor("test", r)
	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.mod.runSwarmReactors(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// TestReactorRunsAtStartOverLoadedEntries checks that the first pass covers
// the entries Load read from disk, which fire no hook.
func TestReactorRunsAtStartOverLoadedEntries(t *testing.T) {
	f := newStoreFixture(t, true)
	loaded := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))
	f.mod.loadSwarmState()

	passes := make(chan []string, 8)
	startModuleReactors(t, f, passIDs(passes))

	if got := recvWithin(t, passes); !slices.Equal(got, []string{loaded.String()}) {
		t.Errorf("first pass saw %v, want [%v]", got, loaded)
	}
}

// TestAddedEntryWakesReactors checks that an entry added after the start
// pass runs the reactors again.
func TestAddedEntryWakesReactors(t *testing.T) {
	f := newStoreFixture(t, true)
	passes := make(chan []string, 8)
	startModuleReactors(t, f, passIDs(passes))
	if got := recvWithin(t, passes); len(got) != 0 {
		t.Fatalf("first pass saw %v, want none", got)
	}

	id, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, astral.GenerateIdentity()))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}

	if got := recvWithin(t, passes); !slices.Equal(got, []string{id.String()}) {
		t.Errorf("pass after the add saw %v, want [%v]", got, id)
	}
}

// TestPokeCoalesces checks that pokes never block and that pokes before a
// pass give one pass.
func TestPokeCoalesces(t *testing.T) {
	r := newSwarmReactors(log.New(nil), time.Now, time.After)
	passes := make(chan []string, 16)
	r.attach("count", passIDs(passes))

	for range 10 {
		r.poke()
	}
	if n := len(r.wake); n != 1 {
		t.Fatalf("10 pokes queued %v wakes, want 1", n)
	}

	stop := startReactors(t, r, &fakeView{}, addedTo(make(chan astral.Object, 1)))
	recvWithin(t, passes) // the pass at start
	recvWithin(t, passes) // the pass of the coalesced pokes
	stop()

	if n := len(passes); n != 0 {
		t.Errorf("%v more passes ran, want none", n)
	}
}

// TestReactorsPassAtFiledAt checks that a request filed 200 ms ahead runs
// the reactors again at its FiledAt, with no poke, and that the loop then
// waits.
func TestReactorsPassAtFiledAt(t *testing.T) {
	r := newSwarmReactors(log.New(nil), time.Now, time.After)
	passes := make(chan time.Time, 8)
	r.attach("clock", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		passes <- time.Now()
		return nil, nil
	}))
	filedAt := time.Now().Add(200 * time.Millisecond)
	view := &fakeView{entries: answerRequestsFiledAt(astral.Time(filedAt))[:1]}

	startReactors(t, r, view, addedTo(make(chan astral.Object, 1)))

	recvWithin(t, passes) // the pass at start
	if at := recvWithin(t, passes); at.Before(filedAt) {
		t.Fatalf("the second pass ran at %v; want one at the FiledAt %v", at, filedAt)
	}
	select {
	case at := <-passes:
		t.Fatalf("a pass ran at %v after the FiledAt; want none", at)
	case <-time.After(quiet):
	}
}

// TestPanicInOneReactorDoesNotStopOthers checks that a panicking or failing
// reactor stops neither the other reactors nor the loop, and that the
// entries a failing reactor returns are still added.
//
// note: resolving the ID of a nil entry panics in the add, as in the store.
func TestPanicInOneReactorDoesNotStopOthers(t *testing.T) {
	r := newSwarmReactors(log.New(nil), time.Now, time.After)
	fromFailing, fromOK := astral.NewString8("failing"), astral.NewString8("ok")
	r.attach("panics", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		panic("boom")
	}))
	r.attach("nil entry", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		return []astral.Object{nil}, nil
	}))
	r.attach("fails", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		return []astral.Object{fromFailing}, errors.New("failed")
	}))
	r.attach("ok", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		return []astral.Object{fromOK}, nil
	}))

	added := make(chan astral.Object, 16)
	startReactors(t, r, &fakeView{}, addedTo(added))

	for pass := range 2 {
		var got []string
		for range 2 {
			got = append(got, recvWithin(t, added).(*astral.String8).String())
		}
		slices.Sort(got)
		if !slices.Equal(got, []string{"failing", "ok"}) {
			t.Errorf("pass %v added %v, want [failing ok]", pass, got)
		}
		r.poke()
	}
}

// TestReactOnFiltersByType checks that ReactOn calls fn for each entry of
// its type in order, collects the entries of every call and joins errors.
func TestReactOnFiltersByType(t *testing.T) {
	userID := astral.GenerateIdentity()
	first := sampleSignedValid(userID, astral.GenerateIdentity())
	second := sampleSignedValid(userID, astral.GenerateIdentity())
	view := &fakeView{entries: []astral.Object{
		nodeContract(userID, astral.GenerateIdentity()), first,
		nodeContract(userID, astral.GenerateIdentity()), second,
	}}
	errFirst := errors.New("first failed")

	r := usermod.ReactOn(func(_ *astral.Context, _ usermod.SwarmView, e *user.SignedExpulsion) ([]astral.Object, error) {
		if e == first {
			return []astral.Object{e}, errFirst
		}
		return []astral.Object{e}, nil
	})
	out, err := r.React(astral.NewContext(nil), view)

	if !errors.Is(err, errFirst) {
		t.Errorf("React error %v, want %v", err, errFirst)
	}
	if !slices.Equal(out, []astral.Object{first, second}) {
		t.Errorf("React returned %v, want the two expulsions in order", out)
	}
}

// TestReactorSeesFakeViewOnly checks that the loop hands a reactor the view
// it runs over, so a reactor runs against a fake view with no store.
func TestReactorSeesFakeViewOnly(t *testing.T) {
	view := &fakeView{entries: []astral.Object{astral.NewString8("entry")}}
	seen := make(chan usermod.SwarmView, 4)
	r := newSwarmReactors(log.New(nil), time.Now, time.After)
	r.attach("seen", reactorFunc(func(_ *astral.Context, v usermod.SwarmView) ([]astral.Object, error) {
		seen <- v
		return nil, nil
	}))

	startReactors(t, r, view, addedTo(make(chan astral.Object, 1)))

	if got := recvWithin(t, seen); got != usermod.SwarmView(view) {
		t.Errorf("reactor saw %T, want the fake view", got)
	}
}

// TestSwarmViewHidesAdd checks that the view of the store a reactor reads
// does not reach the store's Add.
func TestSwarmViewHidesAdd(t *testing.T) {
	store := swarmstate.New(newMemFiles(), swarmstate.UserKinds(), func(astral.Object) error { return nil }, swarmstate.AdmitAnchored(swarmstate.UserKinds(), astral.GenerateIdentity(), nil))
	var v usermod.SwarmView = swarmView{View: store}

	if _, ok := v.(interface {
		Add(*astral.Context, astral.Object) (*astral.ObjectID, error)
	}); ok {
		t.Error("the view adds to the store")
	}
}

// TestReactorSkipsEntryOfExpelledActor checks that a reactor reads an
// expulsion in the store through the view and skips the entry of the
// expelled member, which stays in the set.
func TestReactorSkipsEntryOfExpelledActor(t *testing.T) {
	userID := astral.GenerateIdentity()
	store := swarmstate.New(newMemFiles(), swarmstate.UserKinds(), func(astral.Object) error { return nil }, swarmstate.AdmitAnchored(swarmstate.UserKinds(), userID, nil))
	expelled := nodeContract(userID, astral.GenerateIdentity())
	kept := nodeContract(userID, astral.GenerateIdentity())
	for _, obj := range []astral.Object{expelled, kept, sampleSignedValid(userID, expelled.Subject)} {
		if _, err := store.Add(nil, obj); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}

	r := usermod.ReactOn(func(_ *astral.Context, v usermod.SwarmView, sc *auth.SignedContract) ([]astral.Object, error) {
		if v.Expelled(sc.Subject) {
			return nil, nil
		}
		return []astral.Object{sc}, nil
	})
	out, err := r.React(astral.NewContext(nil), swarmView{store, func() *astral.Identity { return userID }})

	if err != nil {
		t.Fatalf("React: %v", err)
	}
	if len(out) != 1 || !mustID(t, out[0]).IsEqual(mustID(t, kept)) {
		t.Errorf("React returned %v, want only the contract of the member not expelled", out)
	}
	if !store.Has(mustID(t, expelled)) {
		t.Error("the contract of the expelled member left the set")
	}
}

// TestSwarmViewExpelledUsesTheSwarmUser checks that the view counts only the
// expulsions of the swarm's user at the time of the call: after another user
// claims the node, the former user's expulsion stays in the set and expels
// no one. A node with no user, as leaveSwarm leaves it, expels everyone.
func TestSwarmViewExpelledUsesTheSwarmUser(t *testing.T) {
	former, current, subject := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmUser := former
	userOf := func() *astral.Identity { return swarmUser }
	admit := func(set swarmstate.View, obj astral.Object) swarmstate.Verdict {
		return swarmstate.AdmitAnchored(swarmstate.UserKinds(), userOf(), nil)(set, obj)
	}
	store := swarmstate.New(newMemFiles(), swarmstate.UserKinds(), func(astral.Object) error { return nil }, admit)
	if _, err := store.Add(nil, sampleSignedValid(former, subject)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	v := swarmView{store, userOf}

	if !v.Expelled(subject) {
		t.Fatal("the user's expulsion does not count")
	}
	swarmUser = current
	if v.Expelled(subject) {
		t.Error("the former user's expulsion counts after a claim by another user")
	}
	if _, err := store.Add(nil, sampleSignedValid(current, subject)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !v.Expelled(subject) {
		t.Error("the new user's expulsion does not count")
	}
	swarmUser = nil
	if !v.Expelled(subject) || !v.Expelled(current) || !v.Expelled(astral.GenerateIdentity()) {
		t.Error("a node with no user does not report every id expelled")
	}
}
