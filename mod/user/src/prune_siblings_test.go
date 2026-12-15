package user

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// linkTaskScheduler records the scheduled link task of each target and runs
// none. With gate set, the first Schedule closes gate.entered and waits for
// gate.open.
type linkTaskScheduler struct {
	scheduler.Module

	mu    sync.Mutex
	tasks map[string]*cancelTask
	gate  *scheduleGate
}

// scheduleGate holds the first Schedule until open is closed and reports it
// on entered.
type scheduleGate struct {
	entered chan struct{}
	open    chan struct{}
	once    sync.Once
}

func (s *linkTaskScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	link, ok := task.(*linkTask)
	if !ok {
		return nil, errors.New("linkTaskScheduler runs link tasks only")
	}
	if g := s.gate; g != nil {
		g.once.Do(func() {
			close(g.entered)
			<-g.open
		})
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	t := &cancelTask{}
	s.tasks[link.Target.String()] = t
	return t, nil
}

// task returns the link task scheduled for id, or nil.
func (s *linkTaskScheduler) task(id *astral.Identity) *cancelTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tasks[id.String()]
}

// cancelTask is a scheduled task that records its cancel.
type cancelTask struct {
	scheduler.ScheduledTask
	cancelled atomic.Bool
}

func (t *cancelTask) Cancel() { t.cancelled.Store(true) }

// linkerEnv is a module whose swarm is the subjects of the Memberships in its
// SwarmState (setSwarm).
type linkerEnv struct {
	*memberEnv
	sched *linkTaskScheduler
}

func newLinkerEnv(t *testing.T, members ...*astral.Identity) *linkerEnv {
	e := &linkerEnv{memberEnv: newMemberEnv(t), sched: &linkTaskScheduler{tasks: map[string]*cancelTask{}}}
	nodeID := astral.GenerateIdentity()
	e.mod.node = &identityNode{id: nodeID}
	e.mod.log = log.New(nodeID)
	e.mod.Scheduler = e.sched
	e.mod.Nodes = newLinkNodes()
	e.setSwarm(t, append(members, nodeID)...)
	return e
}

// setSwarm adds a Membership for each of members to the SwarmState of the
// module.
//
// note: the set only grows; a member leaves by a ban (seedBans).
func (e *linkerEnv) setSwarm(t *testing.T, members ...*astral.Identity) {
	for _, m := range members {
		e.add(t, memberContract(t, e.issuer, m))
	}
}

// requireLinked fails unless id has a registered, running link task.
func (e *linkerEnv) requireLinked(t *testing.T, id *astral.Identity) {
	t.Helper()
	if _, ok := e.mod.sibs.Get(id.String()); !ok {
		t.Fatalf("%v has no registered link task", id)
	}
	if task := e.sched.task(id); task == nil || task.cancelled.Load() {
		t.Fatalf("the link task of %v is missing or stopped", id)
	}
}

// requireStopped fails unless the link task of id is cancelled and unregistered.
func (e *linkerEnv) requireStopped(t *testing.T, id *astral.Identity) {
	t.Helper()
	if _, ok := e.mod.sibs.Get(id.String()); ok {
		t.Fatalf("%v still has a registered link task", id)
	}
	if task := e.sched.task(id); task == nil || !task.cancelled.Load() {
		t.Fatalf("the link task of %v was not cancelled", id)
	}
}

// TestSiblingLinkerStopsTasksOfFormerMembers: a linker run after a member left
// the swarm stops that member's link task and keeps the others' tasks.
func TestSiblingLinkerStopsTasksOfFormerMembers(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t, a, b)

	e.mod.runSiblingLinker()
	e.requireLinked(t, a)
	e.requireLinked(t, b)
	kept := e.sched.task(a)

	seedBans(t, e.mod, sampleSigned(e.issuer, b))
	e.mod.runSiblingLinker()

	e.requireStopped(t, b)
	e.requireLinked(t, a)
	if e.sched.task(a) != kept {
		t.Fatal("the linker replaced the link task of a current member")
	}
}

// TestClearedContractStopsEverySiblingTask: clearing the active contract stops
// the link task of every sibling.
func TestClearedContractStopsEverySiblingTask(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t, a, b)
	e.mod.runSiblingLinker()

	e.mod.onActiveContractChanged(nil)

	e.requireStopped(t, a)
	e.requireStopped(t, b)
}

// TestSiblingLinkerKeepsTasksWhileTheBansAreUnknown: a read of the swarm that
// fails, as before Run builds the ban set, stops no link task.
func TestSiblingLinkerKeepsTasksWhileTheBansAreUnknown(t *testing.T) {
	a := astral.GenerateIdentity()
	e := newLinkerEnv(t, a)
	e.mod.runSiblingLinker()

	e.mod.bans.Store(nil)
	e.mod.runSiblingLinker()

	e.requireLinked(t, a)
}

// TestClearedContractDuringALinkerRunStopsEverySiblingTask: a linker run that
// read the swarm before the contract was cleared leaves no link task behind.
//
// note: the gate holds the run at its first Schedule, after its read of the
// swarm.
func TestClearedContractDuringALinkerRunStopsEverySiblingTask(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t, a, b)
	q := &scheduleGate{entered: make(chan struct{}), open: make(chan struct{})}
	e.sched.gate = q

	linked := make(chan struct{})
	go func() { e.mod.runSiblingLinker(); close(linked) }()
	<-q.entered

	cleared := make(chan struct{})
	go func() { e.mod.onActiveContractChanged(nil); close(cleared) }()
	select {
	case <-cleared:
	case <-time.After(100 * time.Millisecond):
	}
	close(q.open)
	<-linked
	<-cleared

	e.requireStopped(t, a)
	e.requireStopped(t, b)
}
