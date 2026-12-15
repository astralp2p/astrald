package user

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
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

// waitFor waits up to effectTimeout until the recorder holds n events, and
// returns and forgets them.
func (r *eventRecorder) waitFor(t *testing.T, n int) []astral.Object {
	t.Helper()
	deadline := time.Now().Add(effectTimeout)
	for {
		r.mu.Lock()
		got := len(r.data)
		r.mu.Unlock()
		if got >= n {
			return r.take()
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d events %v; want %d", got, r.take(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func memberContract(t testing.TB, issuer, subject *astral.Identity) *auth.SignedContract {
	t.Helper()
	return memberContractFor(t, issuer, subject, time.Hour)
}

func memberContractFor(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.SignedContract {
	t.Helper()
	return &auth.SignedContract{Contract: membershipContract(t, issuer, subject, validity)}
}

// powerFor is the management contract by which issuer gives subject action,
// expiring after validity, unsigned for a store that checks nothing.
func powerFor(t testing.TB, issuer, subject *astral.Identity, action string, validity time.Duration) *auth.SignedContract {
	t.Helper()
	return &auth.SignedContract{Contract: powerContract(t, issuer, subject, action, validity)}
}

// handClock is a time a test sets by hand.
type handClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *handClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *handClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// memberEnv is a claimed module whose members are the Memberships added to
// its SwarmState (add), a bare one, with the ban set built. Its clock stands
// at the time of newMemberEnv until the test sets it; its events go to a
// recorder and its link tasks to a scheduler that runs none.
type memberEnv struct {
	mod    *Module
	events *eventRecorder
	issuer *astral.Identity
	clock  *handClock
	sched  *linkTaskScheduler
}

func newMemberEnv(t *testing.T) *memberEnv {
	issuer := astral.GenerateIdentity()
	nodeID := astral.GenerateIdentity()
	mod := banModule(t, issuer)
	e := &memberEnv{
		mod:    mod,
		events: &eventRecorder{},
		issuer: issuer,
		clock:  &handClock{t: time.Now()},
		sched:  &linkTaskScheduler{tasks: map[string]*cancelTask{}},
	}
	mod.Events = e.events
	mod.node = &identityNode{id: nodeID}
	mod.log = silentLog(nodeID)
	mod.now = e.clock.now
	mod.Scheduler = e.sched
	mod.Nodes = newLinkNodes()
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

// observe runs one observer pass at the clock of the module and returns its
// wake.
func (e *memberEnv) observe() time.Time {
	return e.mod.observeSwarm(e.clock.now())
}

// requireEvents fails unless the recorded events, which it forgets, are want
// in order.
func (e *memberEnv) requireEvents(t *testing.T, want ...astral.Object) {
	t.Helper()
	got := e.events.take()
	if !slices.EqualFunc(got, want, sameEvent) {
		t.Fatalf("events %v; want %v", got, want)
	}
}

// requireLinked fails unless id has a registered, running link task.
func (e *memberEnv) requireLinked(t *testing.T, id *astral.Identity) {
	t.Helper()
	if _, ok := e.mod.sibs.Get(id.String()); !ok {
		t.Fatalf("%v has no registered link task", id)
	}
	if task := e.sched.task(id); task == nil || task.cancelled.Load() {
		t.Fatalf("the link task of %v is missing or stopped", id)
	}
}

// requireStopped fails unless the link task of id is cancelled and unregistered.
func (e *memberEnv) requireStopped(t *testing.T, id *astral.Identity) {
	t.Helper()
	if _, ok := e.mod.sibs.Get(id.String()); ok {
		t.Fatalf("%v still has a registered link task", id)
	}
	if task := e.sched.task(id); task == nil || !task.cancelled.Load() {
		t.Fatalf("the link task of %v was not cancelled", id)
	}
}

// sameEvent reports whether a and b are member events of one kind naming one
// node.
func sameEvent(a, b astral.Object) bool {
	node := func(o astral.Object) *astral.Identity {
		switch e := o.(type) {
		case *user.SwarmMemberJoined:
			return e.NodeID
		case *user.SwarmMemberLeft:
			return e.NodeID
		case *user.SwarmMemberPowerChanged:
			return e.NodeID
		}
		return nil
	}
	return a.ObjectType() == b.ObjectType() && node(a).IsEqual(node(b))
}

func joined(id *astral.Identity) astral.Object { return &user.SwarmMemberJoined{NodeID: id} }
func left(id *astral.Identity) astral.Object   { return &user.SwarmMemberLeft{NodeID: id} }
func powerChanged(id *astral.Identity) astral.Object {
	return &user.SwarmMemberPowerChanged{NodeID: id}
}

// TestJoinThroughSwarmStateEmitsOneJoined: a Membership added to SwarmState
// emits one SwarmMemberJoined at the next pass; a repeated add and a pass
// over an unchanged set emit nothing.
func TestJoinThroughSwarmStateEmitsOneJoined(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.recordSwarm()
	a := astral.GenerateIdentity()
	ca := memberContract(t, e.issuer, a)

	e.add(t, ca)
	e.observe()
	e.requireEvents(t, joined(a))

	e.add(t, ca)
	e.observe()
	e.requireEvents(t)
}

// TestObserveBeforeRecordEmitsNothing: a pass before Run records a set records
// it without events, and the next pass emits only the changes.
func TestObserveBeforeRecordEmitsNothing(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a))

	e.observe()
	e.requireEvents(t)

	e.add(t, memberContract(t, e.issuer, b))
	e.observe()
	e.requireEvents(t, joined(b))
}

// TestExpulsionEmitsOneLeft: a ban on a member emits one SwarmMemberLeft for
// it and nothing for the others, once.
func TestExpulsionEmitsOneLeft(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContract(t, e.issuer, b))
	e.mod.recordSwarm()

	seedBans(t, e.mod, sampleSigned(e.issuer, b))
	e.observe()
	e.requireEvents(t, left(b))

	e.observe()
	e.requireEvents(t)
}

// TestExpiryEmitsOneLeft: the pass wakes at the expiry of the member whose
// Membership ends first, and emits one SwarmMemberLeft for it there.
func TestExpiryEmitsOneLeft(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	ca, cb := memberContract(t, e.issuer, a), memberContractFor(t, e.issuer, b, time.Minute)
	e.add(t, ca, cb)
	e.mod.recordSwarm()

	wake := e.observe()
	if !wake.Equal(cb.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of b %v", wake, cb.ExpiresAt.Time())
	}
	e.clock.set(wake)
	if next := e.observe(); !next.Equal(ca.ExpiresAt.Time()) {
		t.Errorf("wake after the expiry %v; want the expiry of a %v", next, ca.ExpiresAt.Time())
	}
	e.requireEvents(t, left(b))
}

// TestExpiryWakesAtTheLatestMembershipOfAMember: a member with an overlapping
// renewal arms no wake at the expiry of its earlier Membership.
func TestExpiryWakesAtTheLatestMembershipOfAMember(t *testing.T) {
	e := newMemberEnv(t)
	b := astral.GenerateIdentity()
	renewal := memberContract(t, e.issuer, b)
	e.add(t, memberContractFor(t, e.issuer, b, time.Minute), renewal)

	if wake := e.observe(); !wake.Equal(renewal.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of the renewal %v", wake, renewal.ExpiresAt.Time())
	}
}

// TestExpiryPrunesTheSiblingLinkTask: the pass at the expiry of a member stops
// its link task and keeps the link task of the others.
func TestExpiryPrunesTheSiblingLinkTask(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContractFor(t, e.issuer, b, time.Minute))

	e.clock.set(e.observe())
	e.requireLinked(t, a)
	e.requireLinked(t, b)
	kept := e.sched.task(a)

	e.observe()
	e.requireStopped(t, b)
	e.requireLinked(t, a)
	if e.sched.task(a) != kept {
		t.Error("the pass replaced the link task of a current member")
	}
}

// TestActiveContractClearEmitsLeftForEveryMember: a pass after the active
// contract is cleared emits SwarmMemberLeft for every member and stops every
// link task.
func TestActiveContractClearEmitsLeftForEveryMember(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContract(t, e.issuer, b))
	e.mod.recordSwarm()
	e.observe()

	if err := e.mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	e.mod.onActiveContractChanged(nil)
	if wake := e.observe(); !wake.IsZero() {
		t.Errorf("an unclaimed node armed a wake at %v", wake)
	}

	got := e.events.take()
	if len(got) != 2 || !slices.ContainsFunc(got, func(o astral.Object) bool { return sameEvent(o, left(a)) }) ||
		!slices.ContainsFunc(got, func(o astral.Object) bool { return sameEvent(o, left(b)) }) {
		t.Errorf("events %v; want a left and b left", got)
	}
	e.requireStopped(t, a)
	e.requireStopped(t, b)
}

// TestUnknownBansEmitAndPruneNothing: a pass while the ban set is unknown, as
// before Run builds it, emits nothing, stops no link task and arms no wake.
func TestUnknownBansEmitAndPruneNothing(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	e.add(t, memberContractFor(t, e.issuer, a, time.Minute))
	e.mod.recordSwarm()
	e.observe()

	e.mod.bans.Store(nil)
	e.add(t, memberContract(t, e.issuer, astral.GenerateIdentity()))
	if wake := e.observe(); !wake.IsZero() {
		t.Errorf("a pass with the bans unknown armed a wake at %v", wake)
	}
	e.requireEvents(t)
	e.requireLinked(t, a)
}

// TestAnApplyingEntryCountsAfterItsOnApplied: a pass inside the OnAdded hooks
// of a Membership or of a management contract counts nothing of it; the pass
// its OnApplied pokes emits the change.
func TestAnApplyingEntryCountsAfterItsOnApplied(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	e.mod.recordSwarm()
	var inHook []astral.Object
	e.mod.swarmState.OnAdded(func(*astral.ObjectID, astral.Object) {
		e.observe()
		inHook = append(inHook, e.events.take()...)
	})
	e.mod.swarmState.OnApplied(func(*astral.ObjectID) { e.observe() })

	e.add(t, memberContract(t, e.issuer, a))
	if len(inHook) != 0 {
		t.Errorf("a pass inside the hooks of the Membership emitted %v", inHook)
	}
	e.requireEvents(t, joined(a))

	e.add(t, powerFor(t, e.issuer, a, manageSwarmAction, time.Hour))
	if len(inHook) != 0 {
		t.Errorf("a pass inside the hooks of the management contract emitted %v", inHook)
	}
	e.requireEvents(t, powerChanged(a))
}

// TestOwnMembershipExpiryArmsNoWake: the expiry of this node's own Membership
// arms no wake; the expiry of another member's does.
func TestOwnMembershipExpiryArmsNoWake(t *testing.T) {
	e := newMemberEnv(t)
	member := memberContract(t, e.issuer, astral.GenerateIdentity())
	e.add(t, memberContractFor(t, e.issuer, e.mod.node.Identity(), time.Minute), member)
	if wake := e.observe(); !wake.Equal(member.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the member's expiry %v", wake, member.ExpiresAt.Time())
	}

	alone := newMemberEnv(t)
	alone.add(t, memberContractFor(t, alone.issuer, alone.mod.node.Identity(), time.Minute))
	if wake := alone.observe(); !wake.IsZero() {
		t.Fatalf("this node's own Membership armed a wake at %v", wake)
	}
}

// TestUnclaimedObservesNoMember: an unclaimed node counts no member, emits
// nothing and arms no wake, even when its SwarmState holds Memberships.
func TestUnclaimedObservesNoMember(t *testing.T) {
	e := newMemberEnv(t)
	if err := e.mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	e.add(t, memberContractFor(t, astral.GenerateIdentity(), astral.GenerateIdentity(), time.Minute))
	e.mod.recordSwarm()

	if wake := e.observe(); !wake.IsZero() {
		t.Fatalf("an unclaimed node armed a wake at %v", wake)
	}
	e.requireEvents(t)
}

// TestManagementContractAddEmitsOnePowerChanged: a management contract added
// for a member emits one SwarmMemberPowerChanged for it, once.
func TestManagementContractAddEmitsOnePowerChanged(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a))
	e.mod.recordSwarm()

	e.add(t, powerFor(t, e.issuer, a, manageSwarmAction, time.Hour))
	e.observe()
	e.requireEvents(t, powerChanged(a))

	e.observe()
	e.requireEvents(t)
}

// TestJoinHoldingPowersEmitsJoinedAlone: a member that joins holding a
// management permit emits SwarmMemberJoined alone.
func TestJoinHoldingPowersEmitsJoinedAlone(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.recordSwarm()
	a := astral.GenerateIdentity()

	e.add(t, powerFor(t, e.issuer, a, manageUserDataAction, time.Hour), memberContract(t, e.issuer, a))
	e.observe()
	e.requireEvents(t, joined(a))
}

// TestHolderLeavingEmitsLeftAlone: a ban on a member that holds a management
// permit emits SwarmMemberLeft alone.
func TestHolderLeavingEmitsLeftAlone(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), powerFor(t, e.issuer, a, manageSwarmAction, time.Hour))
	e.mod.recordSwarm()
	if !e.mod.Holds(a, manageSwarmAction) {
		t.Fatal("a holds no ManageSwarmAction before its ban")
	}

	seedBans(t, e.mod, sampleSigned(e.issuer, a))
	e.observe()
	e.requireEvents(t, left(a))
}

// TestManagementExpiryWakesAndEmitsPowerChanged: the pass wakes at the end of
// a member's management permit and emits SwarmMemberPowerChanged for it.
func TestManagementExpiryWakesAndEmitsPowerChanged(t *testing.T) {
	e := newMemberEnv(t)
	a := astral.GenerateIdentity()
	ca, power := memberContract(t, e.issuer, a), powerFor(t, e.issuer, a, manageSwarmAction, time.Minute)
	e.add(t, ca, power)
	e.mod.recordSwarm()

	wake := e.observe()
	if !wake.Equal(power.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the expiry of the power %v", wake, power.ExpiresAt.Time())
	}
	e.requireEvents(t)

	e.clock.set(wake)
	if next := e.observe(); !next.Equal(ca.ExpiresAt.Time()) {
		t.Errorf("wake after the power ended %v; want the Membership's expiry %v", next, ca.ExpiresAt.Time())
	}
	e.requireEvents(t, powerChanged(a))
}

// TestIssuerLosingManageSwarmChangesItsGranteesPower: when the
// ManageSwarmAction of a node ends, the management contract it issued is void
// at read, so the pass at that end emits SwarmMemberPowerChanged for the
// issuer and for its grantee.
func TestIssuerLosingManageSwarmChangesItsGranteesPower(t *testing.T) {
	e := newMemberEnv(t)
	issuer, grantee := astral.GenerateIdentity(), astral.GenerateIdentity()
	issuerPower := powerFor(t, e.issuer, issuer, manageSwarmAction, time.Minute)
	e.add(t,
		memberContract(t, e.issuer, issuer), issuerPower,
		memberContract(t, e.issuer, grantee), powerFor(t, issuer, grantee, manageUserDataAction, time.Hour),
	)
	e.mod.recordSwarm()
	if !e.mod.Holds(grantee, manageUserDataAction) {
		t.Fatal("the grantee holds nothing before the issuer's power ends")
	}

	wake := e.observe()
	if !wake.Equal(issuerPower.ExpiresAt.Time()) {
		t.Fatalf("wake %v; want the end of the issuer's power %v", wake, issuerPower.ExpiresAt.Time())
	}
	e.clock.set(wake)
	e.observe()
	e.requireEvents(t, powerChanged(issuer), powerChanged(grantee))
}

// loopEnv runs the reactor loop of a memberEnv on its clock, with the waits
// of stepClock, and reports each reactor pass on passes.
type loopEnv struct {
	*memberEnv
	steps  *stepClock
	passes chan struct{}
}

// startLoop runs the reactor loop of e, with a reactor that calls gate and
// then reports the pass, until the end of the test. The test records the set
// first (recordSwarm), as Run does.
func startLoop(t *testing.T, e *memberEnv, gate func()) *loopEnv {
	t.Helper()
	l := &loopEnv{memberEnv: e, steps: newStepClock(), passes: make(chan struct{}, 16)}
	e.mod.reactors = newSwarmReactors(e.mod.log, e.clock.now, l.steps.after)
	e.mod.AddSwarmReactor("gate", reactorFunc(func(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
		gate()
		l.passes <- struct{}{}
		return nil, nil
	}))
	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.mod.runSwarmReactors(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return l
}

// TestPokesCoalesceIntoOneEmit: Memberships added while a pass runs give one
// more pass, which emits one SwarmMemberJoined for each.
func TestPokesCoalesceIntoOneEmit(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.recordSwarm()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	l := startLoop(t, e, func() {
		once.Do(func() {
			close(entered)
			<-release
		})
	})
	<-entered

	added := []*astral.Identity{astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()}
	for _, id := range added {
		e.add(t, memberContract(t, e.issuer, id))
	}
	close(release)
	recvWithin(t, l.passes) // the pass at start
	recvWithin(t, l.passes) // the pass of the coalesced pokes

	e.requireEvents(t, joined(added[0]), joined(added[1]), joined(added[2]))
	select {
	case <-l.passes:
		t.Error("the pokes gave more than one pass")
	case <-time.After(quiet):
	}
}

// TestWakeIsRearmedAfterEachPass: the loop waits for the next expiry, passes
// there, and waits for the expiry after it, until no member expires.
func TestWakeIsRearmedAfterEachPass(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	ca, cb := memberContractFor(t, e.issuer, a, time.Minute), memberContractFor(t, e.issuer, b, 2*time.Minute)
	e.add(t, ca, cb)
	e.mod.recordSwarm()
	l := startLoop(t, e, func() {})
	recvWithin(t, l.passes)

	for _, c := range []*auth.SignedContract{ca, cb} {
		if d, want := l.steps.wait(t), c.ExpiresAt.Time().Sub(e.clock.now()); d != want {
			t.Fatalf("the loop waits %v; want %v, to the expiry of %v", d, want, c.Subject)
		}
		e.clock.set(c.ExpiresAt.Time())
		l.steps.step(t)
		recvWithin(t, l.passes)
		e.requireEvents(t, left(c.Subject))
	}
	select {
	case d := <-l.steps.waits:
		t.Errorf("the loop waits %v with no member left to expire", d)
	default:
	}
}

// TestObserverRunsBeforeASlowReactor: a reactor that has not returned does
// not hold up the member events of its pass.
func TestObserverRunsBeforeASlowReactor(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.recordSwarm()
	a := astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a))
	release := make(chan struct{})
	l := startLoop(t, e, func() { <-release })

	got := e.events.waitFor(t, 1)
	if len(got) != 1 || !sameEvent(got[0], joined(a)) {
		t.Errorf("events %v while the reactor runs; want a joined", got)
	}
	close(release)
	recvWithin(t, l.passes)
}
