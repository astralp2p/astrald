package user

import (
	"errors"
	"testing"
	"time"
)

// testPushBuffer sizes the channels of the push fakes: more than any test pushes.
const testPushBuffer = 16

var errUnreachable = errors.New("route not found")

// stepClock is a clock the test advances: each wait is recorded, and it ends
// when the test calls step.
type stepClock struct {
	waits chan time.Duration
	fire  chan time.Time
}

func newStepClock() *stepClock {
	return &stepClock{waits: make(chan time.Duration, testPushBuffer), fire: make(chan time.Time)}
}

func (c *stepClock) after(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.fire
}

// wait returns the next wait the module started.
func (c *stepClock) wait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(effectTimeout):
		t.Fatal("the module started no wait")
		return 0
	}
}

// step ends the current wait.
func (c *stepClock) step(t *testing.T) {
	t.Helper()
	select {
	case c.fire <- time.Time{}:
	case <-time.After(effectTimeout):
		t.Fatal("the module is not waiting")
	}
}

// requireDone waits for done to close.
func requireDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(effectTimeout):
		t.Fatal("the call did not return")
	}
}
