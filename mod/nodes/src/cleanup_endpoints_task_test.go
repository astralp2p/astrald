package nodes

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// cleanupFailingScheduler is a scheduler whose Schedule fails and counts its calls.
type cleanupFailingScheduler struct {
	scheduler.Module
	err   error
	calls int
}

func (s *cleanupFailingScheduler) Schedule(scheduler.Task, ...scheduler.Done) (scheduler.ScheduledTask, error) {
	s.calls++
	return nil, s.err
}

// cleanupTestModule returns a module whose scheduler records what is scheduled.
func cleanupTestModule(t *testing.T) (*Module, *fakeScheduler) {
	t.Helper()

	mod := moduleAPIModule(t)
	sched := &fakeScheduler{}
	mod.Scheduler = sched
	return mod, sched
}

// seedExpiredRow stores a row of id that expired longer ago than the cleanup grace.
func seedExpiredRow(t *testing.T, mod *Module, id *astral.Identity) {
	t.Helper()

	expired := time.Now().Add(-nodesmod.CleanupGrace - time.Hour).UTC()
	if err := mod.db.AddEndpoint(id, "tcp", "192.0.2.1:1", &expired); err != nil {
		t.Fatalf("seed row: %v", err)
	}
}

// requireNoEndpointRows fails unless id has no row in the endpoints table, expired or not.
func requireNoEndpointRows(t *testing.T, mod *Module, id *astral.Identity) {
	t.Helper()

	var left []*dbEndpoint
	if err := mod.db.Where("identity = ?", id).Find(&left).Error; err != nil || len(left) != 0 {
		t.Fatalf("endpoint rows %v (%v); want the expired row deleted", left, err)
	}
}

// TestCleanupEndpointsTaskNamesItself: the task made by the module reports its
// scheduler name.
func TestCleanupEndpointsTaskNamesItself(t *testing.T) {
	mod, _ := cleanupTestModule(t)

	if got := mod.NewCleanupEndpointsTask().String(); got != "nodes.cleanup_endpoints" {
		t.Fatalf("String is %q; want nodes.cleanup_endpoints", got)
	}
}

// TestCleanupEndpointsTaskSchedulesItselfAfterTheInterval: a run deletes an
// expired row and schedules one cleanup task that waits out the cleanup
// interval.
func TestCleanupEndpointsTaskSchedulesItselfAfterTheInterval(t *testing.T) {
	mod, sched := cleanupTestModule(t)
	id := astral.GenerateIdentity()
	seedExpiredRow(t, mod, id)

	if err := mod.NewCleanupEndpointsTask().Run(mod.ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	requireNoEndpointRows(t, mod, id)
	runs := scheduledTasks[*CleanupEndpointsTask](sched)
	if len(runs) != 1 {
		t.Fatalf("%v cleanup tasks scheduled; want 1", len(runs))
	}
	if d := runs[0].delay; d > nodesmod.CleanupInterval || d < nodesmod.CleanupInterval-time.Minute {
		t.Fatalf("the next run waits %v; want about %v", d, nodesmod.CleanupInterval)
	}
}

// TestCleanupEndpointsTaskAnswersScheduleError: Schedule fails, so Run answers
// that error after it deleted the expired row.
func TestCleanupEndpointsTaskAnswersScheduleError(t *testing.T) {
	mod, _ := cleanupTestModule(t)
	errSched := errors.New("scheduler stopped")
	failing := &cleanupFailingScheduler{err: errSched}
	mod.Scheduler = failing
	id := astral.GenerateIdentity()
	seedExpiredRow(t, mod, id)

	if err := mod.NewCleanupEndpointsTask().Run(mod.ctx); !errors.Is(err, errSched) {
		t.Fatalf("Run answered %v; want %v", err, errSched)
	}

	requireNoEndpointRows(t, mod, id)
	if failing.calls != 1 {
		t.Fatalf("Schedule called %v times; want once", failing.calls)
	}
}

// TestCleanupEndpointsTaskAnswersExpiredDeleteError: the sql.DB is closed
// before Run, so Run answers the delete error and schedules nothing.
func TestCleanupEndpointsTaskAnswersExpiredDeleteError(t *testing.T) {
	mod, sched := cleanupTestModule(t)
	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql.DB: %v", err)
	}

	if err := mod.NewCleanupEndpointsTask().Run(mod.ctx); err == nil {
		t.Fatal("Run answered nil; want the delete error")
	}

	if n := len(scheduledTasks[*CleanupEndpointsTask](sched)); n != 0 {
		t.Fatalf("%v cleanup tasks scheduled; want none", n)
	}
}

// TestCleanupEndpointsTaskAnswersHealthDeleteError: the health table is
// dropped before Run, so Run answers the delete error and schedules nothing.
func TestCleanupEndpointsTaskAnswersHealthDeleteError(t *testing.T) {
	mod, sched := cleanupTestModule(t)
	if err := mod.db.Migrator().DropTable(&dbEndpointHealth{}); err != nil {
		t.Fatalf("drop health table: %v", err)
	}

	if err := mod.NewCleanupEndpointsTask().Run(mod.ctx); err == nil {
		t.Fatal("Run answered nil; want the delete error")
	}

	if n := len(scheduledTasks[*CleanupEndpointsTask](sched)); n != 0 {
		t.Fatalf("%v cleanup tasks scheduled; want none", n)
	}
}
