package scheduler

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/scheduler"
)

func noopTask() scheduler.Task {
	return scheduler.Func("noop", func(*astral.Context) error { return nil })
}

// TestScheduleRefusesWhenContextIsCanceled covers Schedule and isRunning: a module whose
// context is already done refuses new tasks with ErrNotRunning.
func TestScheduleRefusesWhenContextIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	mod := &Module{log: &log.Logger{}, ctx: astral.NewContext(ctx)}

	sTask, err := mod.Schedule(noopTask())
	if !errors.Is(err, scheduler.ErrNotRunning) {
		t.Fatalf("Schedule error = %v; want %v", err, scheduler.ErrNotRunning)
	}
	if sTask != nil {
		t.Fatalf("Schedule returned task %v; want nil", sTask)
	}
}

// TestScheduleRefusesBeforeRun covers isRunning: a module that Run has not yet started
// has no context and refuses new tasks with ErrNotRunning.
func TestScheduleRefusesBeforeRun(t *testing.T) {
	mod := &Module{log: &log.Logger{}}

	sTask, err := mod.Schedule(noopTask())
	if !errors.Is(err, scheduler.ErrNotRunning) {
		t.Fatalf("Schedule error = %v; want %v", err, scheduler.ErrNotRunning)
	}
	if sTask != nil {
		t.Fatalf("Schedule returned task %v; want nil", sTask)
	}
}

// TestReadyIsOpenBeforeRun covers Ready: the channel stays open until Run closes it.
func TestReadyIsOpenBeforeRun(t *testing.T) {
	mod := &Module{ready: make(chan struct{})}

	select {
	case <-mod.Ready():
		t.Fatal("Ready is closed before Run")
	default:
	}
}

// TestRunClosesReadyAndStopsOnCancel covers Run: Run closes Ready once it stores the
// context, accepts tasks while running, and returns nil with the module refusing new
// tasks once the context is canceled.
func TestRunClosesReadyAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mod := &Module{log: &log.Logger{}, ready: make(chan struct{})}

	runErr := make(chan error, 1)
	go func() { runErr <- mod.Run(astral.NewContext(ctx)) }()

	<-mod.Ready()

	sTask, err := mod.Schedule(noopTask())
	if err != nil {
		t.Fatalf("Schedule while running returned %v; want nil", err)
	}
	<-sTask.Done()

	cancel()
	if err := <-runErr; err != nil {
		t.Fatalf("Run returned %v; want nil", err)
	}

	if _, err := mod.Schedule(noopTask()); !errors.Is(err, scheduler.ErrNotRunning) {
		t.Fatalf("Schedule after cancel error = %v; want %v", err, scheduler.ErrNotRunning)
	}
}
