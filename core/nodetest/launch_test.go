package nodetest

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// recordingTB is fatalT that also records the cleanups a test registers, and runs no cleanup
// itself.
// why no lock: the test reads both records only after the goroutine that wrote them ended.
type recordingTB struct {
	fatalT
	cleanups []func()
}

func (t *recordingTB) Cleanup(fn func()) {
	t.cleanups = append(t.cleanups, fn)
}

// TestNodeThatEndsDuringStartReleasesItsCleanup: a node whose run returns before it is ready
// fails the test with the run's error, and every cleanup it registered still returns, so the
// test ends instead of waiting for the go test timeout.
func TestNodeThatEndsDuringStartReleasesItsCleanup(t *testing.T) {
	rec := &recordingTB{fatalT: fatalT{TB: t}}
	run := func(*astral.Context) error { return errors.New("no config") }
	ready := func(*astral.Context) bool { return false }

	started := make(chan struct{})
	go func() {
		defer close(started)
		launch(rec, run, ready)
	}()
	<-started

	if !strings.Contains(rec.fatal, "no config") {
		t.Fatalf("the failed start recorded %q; want the run error", rec.fatal)
	}
	if len(rec.cleanups) == 0 {
		t.Fatal("the failed start registered no cleanup")
	}
	for i, cleanup := range rec.cleanups {
		done := make(chan struct{})
		go func() {
			defer close(done)
			cleanup()
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("cleanup %d of the failed start did not return within 5s", i)
		}
	}
}
