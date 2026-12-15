package user

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// linkTaskScheduler records the scheduled link task of each target and runs
// none.
type linkTaskScheduler struct {
	scheduler.Module

	mu    sync.Mutex
	tasks map[string]*cancelTask
}

func (s *linkTaskScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	link, ok := task.(*linkTask)
	if !ok {
		return nil, errors.New("linkTaskScheduler runs link tasks only")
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

// newLinkerEnv is a memberEnv whose swarm is members and this node.
func newLinkerEnv(t *testing.T, members ...*astral.Identity) *memberEnv {
	e := newMemberEnv(t)
	for _, m := range append(members, e.mod.node.Identity()) {
		e.add(t, memberContract(t, e.issuer, m))
	}
	return e
}

// TestSiblingLinkerStopsTasksOfFormerMembers: a pass after a member left the
// swarm stops that member's link task and keeps the others' tasks, and no
// pass gives this node a link task of its own.
func TestSiblingLinkerStopsTasksOfFormerMembers(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t, a, b)

	e.observe()
	e.requireLinked(t, a)
	e.requireLinked(t, b)
	kept := e.sched.task(a)

	seedBans(t, e.mod, sampleSigned(e.issuer, b))
	e.observe()

	e.requireStopped(t, b)
	e.requireLinked(t, a)
	if e.sched.task(a) != kept {
		t.Fatal("the linker replaced the link task of a current member")
	}
	if e.sched.task(e.mod.node.Identity()) != nil {
		t.Fatal("the linker gave this node a link task")
	}
}

// TestClearedContractStopsEverySiblingTask: the pass after the active contract
// is cleared stops the link task of every sibling.
func TestClearedContractStopsEverySiblingTask(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e := newLinkerEnv(t, a, b)
	e.observe()

	if err := e.mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	e.mod.onActiveContractChanged(nil)
	e.observe()

	e.requireStopped(t, a)
	e.requireStopped(t, b)
}
