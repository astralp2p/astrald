package user

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// eventRecorder records every emitted event's data.
type eventRecorder struct {
	mu   sync.Mutex
	data []astral.Object
}

func (r *eventRecorder) Emit(data astral.Object) *events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = append(r.data, data)
	return &events.Event{Data: data}
}

// take returns the recorded events and forgets them.
func (r *eventRecorder) take() []astral.Object {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.data
	r.data = nil
	return d
}

func memberContract(t testing.TB, issuer, subject *astral.Identity) *auth.SignedContract {
	t.Helper()
	return memberContractFor(t, issuer, subject, time.Hour)
}

func memberContractFor(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.SignedContract {
	t.Helper()
	return &auth.SignedContract{Contract: membershipContract(t, issuer, subject, validity)}
}

// memberEnv is a claimed module whose members are the Memberships added to
// its SwarmState (add), a bare one, with the ban set built. clock counts the
// reads of its clock.
type memberEnv struct {
	mod    *Module
	events *eventRecorder
	issuer *astral.Identity
	clock  atomic.Uint64
}

func newMemberEnv(t *testing.T) *memberEnv {
	issuer := astral.GenerateIdentity()
	mod := banModule(t, issuer)
	e := &memberEnv{mod: mod, events: &eventRecorder{}, issuer: issuer}
	mod.Events = e.events
	mod.node = &identityNode{id: astral.GenerateIdentity()}
	mod.now = func() time.Time {
		e.clock.Add(1)
		return time.Now()
	}
	t.Cleanup(e.stopExpiry)
	return e
}

// add adds contracts to the SwarmState of the module.
func (e *memberEnv) add(t testing.TB, contracts ...*auth.SignedContract) {
	t.Helper()
	for _, sc := range contracts {
		if _, err := e.mod.swarmState.Add(astral.NewContext(nil), sc); err != nil {
			t.Fatalf("add the contract to SwarmState: %v", err)
		}
	}
}

func (e *memberEnv) stopExpiry() {
	e.mod.swarm.mu.Lock()
	defer e.mod.swarm.mu.Unlock()
	e.mod.stopExpiry()
}

// One event per membership change, through the indexing hook and through an
// expulsion; none when the member set is unchanged.
func TestPublishSwarmEmitsOneEventPerChange(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a))
	e.mod.recordSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("recording the first set emitted %v", got)
	}

	b := astral.GenerateIdentity()
	cb := memberContract(t, e.issuer, b)
	e.add(t, cb)
	e.mod.onContractIndexed(cb)
	got := e.events.take()
	if len(got) != 1 {
		t.Fatalf("%d events; want one joined", len(got))
	}
	if j, ok := got[0].(*user.SwarmMemberJoined); !ok || !j.NodeID.IsEqual(b) {
		t.Fatalf("got %v; want %v joined", got[0], b)
	}

	e.mod.onContractIndexed(cb)
	e.mod.publishSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("an unchanged set emitted %v", got)
	}

	seedBans(t, e.mod, sampleSigned(e.issuer, b))
	e.mod.publishSwarm()
	got = e.events.take()
	if len(got) != 1 {
		t.Fatalf("%d events; want one left", len(got))
	}
	if l, ok := got[0].(*user.SwarmMemberLeft); !ok || !l.NodeID.IsEqual(b) {
		t.Fatalf("got %v; want %v left", got[0], b)
	}
}

// A contract that is not a node contract never republishes the set.
func TestIndexedNonNodeContractPublishesNothing(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.recordSwarm()
	e.add(t, memberContract(t, e.issuer, astral.GenerateIdentity()))
	e.mod.onContractIndexed(&auth.SignedContract{Contract: &auth.Contract{Issuer: e.issuer, Subject: astral.GenerateIdentity()}})
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("a non-node contract emitted %v", got)
	}
}

// TestOnContractIndexedStartsSiblingLinker: a membership indexed after Run,
// on any path, gives its unlinked subject a link task.
func TestOnContractIndexedStartsSiblingLinker(t *testing.T) {
	e := newLinkerEnv(t)
	e.mod.ready = make(chan struct{})
	close(e.mod.ready)
	a := astral.GenerateIdentity()
	e.setSwarm(t, a, e.mod.node.Identity())

	e.mod.onContractIndexed(memberContract(t, e.issuer, a))

	e.requireLinked(t, a)
}

// TestOnContractIndexedIgnoresOtherContracts: a contract that is not a
// membership runs no linker, so an unlinked member gets no link task.
func TestOnContractIndexedIgnoresOtherContracts(t *testing.T) {
	e := newLinkerEnv(t)
	e.mod.ready = make(chan struct{})
	close(e.mod.ready)
	a := astral.GenerateIdentity()
	e.setSwarm(t, a, e.mod.node.Identity())

	e.mod.onContractIndexed(&auth.SignedContract{Contract: &auth.Contract{Issuer: e.issuer, Subject: a}})

	if _, ok := e.mod.sibs.Get(a.String()); ok {
		t.Fatalf("a non-node contract gave %v a link task", a)
	}
}

// TestOnContractIndexedBeforeReadyStartsNoLinker: a membership indexed before
// Run closes ready starts no link task; Run links the swarm itself.
func TestOnContractIndexedBeforeReadyStartsNoLinker(t *testing.T) {
	e := newLinkerEnv(t)
	e.mod.ready = make(chan struct{})
	a := astral.GenerateIdentity()
	e.setSwarm(t, a, e.mod.node.Identity())

	e.mod.onContractIndexed(memberContract(t, e.issuer, a))

	if _, ok := e.mod.sibs.Get(a.String()); ok {
		t.Fatalf("a membership indexed before ready gave %v a link task", a)
	}
}

// Before Run records the first set, nothing is published.
func TestPublishSwarmBeforeRecordEmitsNothing(t *testing.T) {
	e := newMemberEnv(t)
	e.add(t, memberContract(t, e.issuer, astral.GenerateIdentity()))
	e.mod.publishSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("publishing before Run emitted %v", got)
	}
}

// A member whose only contract expires leaves the published set at expiry:
// one SwarmMemberLeft for it and no other event.
func TestExpiryEmitsOneMemberLeft(t *testing.T) {
	t.Parallel()
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContractFor(t, e.issuer, b, 2*time.Second))
	e.mod.recordSwarm()

	time.Sleep(4 * time.Second)
	got := e.events.take()
	if len(got) != 1 {
		t.Fatalf("%d events %v; want one left", len(got), got)
	}
	if l, ok := got[0].(*user.SwarmMemberLeft); !ok || !l.NodeID.IsEqual(b) {
		t.Fatalf("got %v; want %v left", got[0], b)
	}
}

// A member with an overlapping later contract stays: the timer waits for the
// latest contract of each subject, so no republish runs at the earlier expiry.
func TestExpiryUsesLatestContractPerSubject(t *testing.T) {
	t.Parallel()
	e := newMemberEnv(t)
	b := astral.GenerateIdentity()
	e.add(t, memberContractFor(t, e.issuer, b, 2*time.Second), memberContract(t, e.issuer, b))
	e.mod.recordSwarm()
	e.clock.Store(0)

	time.Sleep(3500 * time.Millisecond)
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("the earlier contract's expiry emitted %v", got)
	}
	if n := e.clock.Load(); n != 0 {
		t.Fatalf("a republish ran at the earlier expiry (%d clock reads)", n)
	}
}

// Republishing re-arms the one stored timer: many publishes before the
// deadline give one republish at it.
func TestRepublishKeepsOneTimer(t *testing.T) {
	t.Parallel()
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContractFor(t, e.issuer, b, 2*time.Second))
	e.mod.recordSwarm()
	for range 100 {
		e.mod.publishSwarm()
	}
	e.clock.Store(0)

	time.Sleep(4 * time.Second)
	// note: one republish reads the clock three times: LocalSwarm, and the
	// re-arm's read of the members and its delay.
	if n := e.clock.Load(); n != 3 {
		t.Fatalf("%d clock reads after the deadline; want 3 (one republish)", n)
	}
	if got := e.events.take(); len(got) != 1 {
		t.Fatalf("%d events %v; want one left", len(got), got)
	}
}

// The expiry of this node's own contract arms no republish.
func TestOwnExpiryArmsNothing(t *testing.T) {
	e := newMemberEnv(t)
	own := memberContractFor(t, e.issuer, e.mod.node.Identity(), 2*time.Second)
	member := memberContract(t, e.issuer, astral.GenerateIdentity())
	e.add(t, own, member)
	if got, want := e.mod.nextMemberExpiry(), member.ExpiresAt.Time(); !got.Equal(want) {
		t.Fatalf("next expiry %v; want the member's %v", got, want)
	}

	alone := newMemberEnv(t)
	alone.add(t, memberContractFor(t, alone.issuer, alone.mod.node.Identity(), 2*time.Second))
	alone.mod.recordSwarm()
	if alone.mod.swarm.expiry != nil {
		t.Fatal("this node's own contract armed the expiry timer")
	}
}

// An unclaimed node arms no expiry timer.
func TestUnclaimedArmsNothing(t *testing.T) {
	store := bareStore()
	sc := memberContractFor(t, astral.GenerateIdentity(), astral.GenerateIdentity(), 2*time.Second)
	if _, err := store.Add(astral.NewContext(nil), sc); err != nil {
		t.Fatal(err)
	}
	mod := &Module{db: testDB(t), node: &identityNode{id: astral.GenerateIdentity()}, now: time.Now, swarmState: store}
	mod.Events = &eventRecorder{}
	mod.recordSwarm()
	if mod.swarm.expiry != nil {
		t.Fatal("an unclaimed node armed the expiry timer")
	}
}
