package user

import (
	"sync"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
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

func memberContract(t testing.TB, issuer, subject *astral.Identity) *authapi.SignedContract {
	t.Helper()
	return memberContractFor(t, issuer, subject, time.Hour)
}

func memberContractFor(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *authapi.SignedContract {
	t.Helper()
	return &authapi.SignedContract{Contract: membershipOf(t, issuer, subject, validity)}
}

// stageMembers replaces the SwarmState of mod with one that holds contracts.
//
// why a new store: SwarmState is grow-only, and a test that removes a member
// starts from a new set.
func stageMembers(t testing.TB, mod *Module, contracts ...*authapi.SignedContract) {
	t.Helper()
	mod.swarmState = bareStore()
	for _, sc := range contracts {
		if _, err := mod.swarmState.Add(astral.NewContext(nil), sc); err != nil {
			t.Fatalf("add the contract %v -> %v: %v", sc.Issuer, sc.Subject, err)
		}
	}
}

type memberEnv struct {
	mod    *Module
	events *eventRecorder
	issuer *astral.Identity
}

func newMemberEnv(t *testing.T) *memberEnv {
	issuer := astral.GenerateIdentity()
	mod := banModule(t, issuer)
	e := &memberEnv{mod: mod, events: &eventRecorder{}, issuer: issuer}
	mod.Events = e.events
	mod.node = &identityNode{id: astral.GenerateIdentity()}
	mod.reactors = newSwarmReactors(log.New(nil))
	mod.now = time.Now
	t.Cleanup(e.stopExpiry)
	return e
}

func (e *memberEnv) stage(t testing.TB, contracts ...*authapi.SignedContract) {
	t.Helper()
	stageMembers(t, e.mod, contracts...)
}

func (e *memberEnv) stopExpiry() {
	e.mod.swarm.mu.Lock()
	defer e.mod.swarm.mu.Unlock()
	e.mod.stopExpiry()
}

// One event per membership change in SwarmState, through an added membership
// and through an expulsion; none when the member set is unchanged.
func TestPublishSwarmEmitsOneEventPerChange(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.stage(t, memberContract(t, e.issuer, a))
	e.mod.recordSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("recording the first set emitted %v", got)
	}

	if _, err := e.mod.swarmState.Add(astral.NewContext(nil), memberContract(t, e.issuer, b)); err != nil {
		t.Fatalf("add the membership of %v: %v", b, err)
	}
	e.mod.publishSwarm()
	got := e.events.take()
	if len(got) != 1 {
		t.Fatalf("%d events; want one joined", len(got))
	}
	if j, ok := got[0].(*user.SwarmMemberJoined); !ok || !j.NodeID.IsEqual(b) {
		t.Fatalf("got %v; want %v joined", got[0], b)
	}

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

// A contract in SwarmState that is not a membership adds no member.
func TestNonMembershipContractPublishesNothing(t *testing.T) {
	e := newMemberEnv(t)
	e.stage(t)
	e.mod.recordSwarm()
	other := &authapi.SignedContract{Contract: &authapi.Contract{Issuer: e.issuer, Subject: astral.GenerateIdentity(), ExpiresAt: astral.Time(time.Now().Add(time.Hour))}}
	if _, err := e.mod.swarmState.Add(astral.NewContext(nil), other); err != nil {
		t.Fatalf("add the contract: %v", err)
	}
	e.mod.publishSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("a contract that is not a membership emitted %v", got)
	}
}

// TestMembersReactorRunsSiblingLinker: a pass of the reactor loop gives a
// member in SwarmState without a link task its link task.
func TestMembersReactorRunsSiblingLinker(t *testing.T) {
	e := newLinkerEnv(t)
	a := astral.GenerateIdentity()
	e.setSwarm(t, a, e.mod.node.Identity())
	e.mod.recordSwarm()

	if _, err := (membersReactor{e.mod}).React(nil, nil); err != nil {
		t.Fatalf("React: %v", err)
	}

	e.requireLinked(t, a)
}

// Before Run records the first set, nothing is published.
func TestPublishSwarmBeforeRecordEmitsNothing(t *testing.T) {
	e := newMemberEnv(t)
	e.stage(t, memberContract(t, e.issuer, astral.GenerateIdentity()))
	e.mod.publishSwarm()
	if got := e.events.take(); len(got) != 0 {
		t.Fatalf("publishing before Run emitted %v", got)
	}
}

// A member whose only contract expires leaves at the expiry: the timer pokes
// the running reactor loop, and its pass emits one SwarmMemberLeft for the
// member and no other event.
func TestExpiryEmitsOneMemberLeftThroughTheLoop(t *testing.T) {
	t.Parallel()
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t)
	e.stage(t, memberContract(t, e.issuer, a), memberContractFor(t, e.issuer, b, 2*time.Second))
	e.mod.recordSwarm()
	e.mod.reactors.attach("members", membersReactor{e.mod})
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	go e.mod.reactors.run(ctx, swarmView{e.mod.swarmState, e.mod.Identity}, e.mod.swarmState.Window, e.mod.swarmState.Add)

	deadline := time.Now().Add(4 * time.Second)
	var got []astral.Object
	for len(got) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		got = e.events.take()
	}
	if len(got) != 1 {
		t.Fatalf("%d events %v; want one left", len(got), got)
	}
	if l, ok := got[0].(*user.SwarmMemberLeft); !ok || !l.NodeID.IsEqual(b) {
		t.Fatalf("got %v; want %v left", got[0], b)
	}
}

// A member with an overlapping later contract stays: the next expiry is the
// latest contract of each subject.
func TestExpiryUsesLatestContractPerSubject(t *testing.T) {
	e := newMemberEnv(t)
	b := astral.GenerateIdentity()
	later := memberContract(t, e.issuer, b)
	e.stage(t, memberContractFor(t, e.issuer, b, 2*time.Second), later)

	if got, want := e.mod.nextMemberExpiry(), later.ExpiresAt.Time(); !got.Equal(want) {
		t.Fatalf("next expiry %v; want the later contract's %v", got, want)
	}
}

// The expiry of this node's own contract arms no timer.
func TestOwnExpiryArmsNothing(t *testing.T) {
	e := newMemberEnv(t)
	own := memberContractFor(t, e.issuer, e.mod.node.Identity(), 2*time.Second)
	member := memberContract(t, e.issuer, astral.GenerateIdentity())
	e.stage(t, own, member)
	if got, want := e.mod.nextMemberExpiry(), member.ExpiresAt.Time(); !got.Equal(want) {
		t.Fatalf("next expiry %v; want the member's %v", got, want)
	}
	e.stage(t, own)
	e.mod.recordSwarm()
	if e.mod.swarm.expiry != nil {
		t.Fatal("this node's own contract armed the expiry timer")
	}
}

// An unclaimed node arms no expiry timer.
func TestUnclaimedArmsNothing(t *testing.T) {
	issuer := astral.GenerateIdentity()
	mod := &Module{db: testDB(t), node: &identityNode{id: astral.GenerateIdentity()}, now: time.Now}
	stageMembers(t, mod, memberContractFor(t, issuer, astral.GenerateIdentity(), 2*time.Second))
	mod.Events = &eventRecorder{}
	mod.recordSwarm()
	if mod.swarm.expiry != nil {
		t.Fatal("an unclaimed node armed the expiry timer")
	}
}
