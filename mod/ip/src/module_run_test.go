package ip

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// moduleRunLogLines forwards the text of every entry a logger emits.
type moduleRunLogLines chan string

func (c moduleRunLogLines) LogEntry(e *log.Entry) {
	var parts []string
	for _, o := range e.Objects {
		parts = append(parts, astral.Stringify(o))
	}
	select {
	case c <- strings.Join(parts, ""):
	default:
	}
}

// moduleRunFailingModule returns a module whose interface listing fails and a
// channel that receives every line the module logs.
//
// note: Events stays nil. A watcher that went on to emit an event would panic.
func moduleRunFailingModule(t *testing.T) (*Module, moduleRunLogLines) {
	t.Helper()

	stubInterfaceAddrs(t, nil, errors.New("interfaces unavailable"))

	// why: a struct-literal logger starts no pump and writes nothing to stdout.
	l := &log.Logger{}
	lines := make(moduleRunLogLines, 16)
	l.AddLogger(lines)

	return &Module{log: l}, lines
}

// moduleRunAwaitLine waits for a logged line that contains want.
func moduleRunAwaitLine(t *testing.T, lines moduleRunLogLines, want string) {
	t.Helper()

	deadline := time.After(10 * time.Second)
	for {
		select {
		case line := <-lines:
			if strings.Contains(line, want) {
				return
			}
		case <-deadline:
			t.Fatalf("no log line contains %q", want)
		}
	}
}

// TestWatchAddressesReturnsWhenListingFails: when the first interface listing
// fails, the watcher logs that monitoring is disabled and returns without
// waiting for its context.
func TestWatchAddressesReturnsWhenListingFails(t *testing.T) {
	mod, lines := moduleRunFailingModule(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		mod.watchAddresses(context.Background())
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("watchAddresses did not return after the listing failed")
	}
	moduleRunAwaitLine(t, lines, "network interface monitoring disabled")
}

// TestRunReturnsNilWhenCancelled: Run starts the address watcher, blocks
// until its context ends, and then returns nil.
func TestRunReturnsNilWhenCancelled(t *testing.T) {
	mod, lines := moduleRunFailingModule(t)

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- mod.Run(ctx) }()

	// why: the watcher has read InterfaceAddrs once it logs, so the stub's
	// cleanup cannot race with it.
	moduleRunAwaitLine(t, lines, "network interface monitoring disabled")

	select {
	case err := <-result:
		t.Fatalf("Run returned %v before its context ended", err)
	default:
	}

	cancel()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Run returned %v; want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

// TestModuleStringIsModuleName: the module names itself "ip".
func TestModuleStringIsModuleName(t *testing.T) {
	if got := (&Module{}).String(); got != "ip" {
		t.Fatalf("String() = %q; want %q", got, "ip")
	}
}
