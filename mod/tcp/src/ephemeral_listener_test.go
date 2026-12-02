package tcp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
)

// ephemeralListenerHandler accepts nothing; no test in this file dials a listener.
func ephemeralListenerHandler(context.Context, exonetmod.Conn) (bool, error) {
	return false, nil
}

// ephemeralListenerContext returns a context the test cancels when it ends.
func ephemeralListenerContext(t *testing.T) *astral.Context {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	return ctx
}

// ephemeralListenerAwaitEmpty waits, up to 5 s, until the module holds no
// ephemeral listener.
//
// why: the Run goroutine removes the map entry after Run returns and signals
// nothing, so the map is polled against a deadline.
func ephemeralListenerAwaitEmpty(t *testing.T, mod *Module) {
	t.Helper()

	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)

	for mod.ephemeralListeners.Len() != 0 {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("%d ephemeral listeners left after Run failed; want none", mod.ephemeralListeners.Len())
		}
	}
}

// TestCreateEphemeralListenerRejectsSamePortTwice pins that a second listener
// on a port that already has one is refused with ErrEphemeralListenerExists.
//
// note: port 0 binds an OS-chosen port, so the first listener's Run never fails
// to listen and its map entry stays until the test closes it.
func TestCreateEphemeralListenerRejectsSamePortTwice(t *testing.T) {
	mod, _ := serverRunModule()
	ctx := ephemeralListenerContext(t)

	if err := mod.CreateEphemeralListener(ctx, 0, ephemeralListenerHandler); err != nil {
		t.Fatalf("first create: %v", err)
	}
	t.Cleanup(func() { mod.CloseEphemeralListener(0) })

	err := mod.CreateEphemeralListener(ctx, 0, ephemeralListenerHandler)
	if !errors.Is(err, tcpmod.ErrEphemeralListenerExists) {
		t.Fatalf("second create returned %v; want %v", err, tcpmod.ErrEphemeralListenerExists)
	}

	if n := mod.ephemeralListeners.Len(); n != 1 {
		t.Fatalf("holds %d ephemeral listeners; want 1", n)
	}
}

// TestCreateEphemeralListenerRemovesEntryWhenRunFails pins that a listener
// whose port is taken removes itself from the map once its Run fails.
func TestCreateEphemeralListenerRemovesEntryWhenRunFails(t *testing.T) {
	port := serverRunHoldPort(t)
	mod, sink := serverRunModule()

	if err := mod.CreateEphemeralListener(ephemeralListenerContext(t), port, ephemeralListenerHandler); err != nil {
		t.Fatalf("create: %v", err)
	}

	ephemeralListenerAwaitEmpty(t, mod)

	if !sink.contains("ephemeral listener error") {
		t.Fatal("the failed Run was not logged")
	}
}

// TestCloseEphemeralListenerRejectsUnknownPort pins that closing a port with no
// listener returns ErrEphemeralListenerNotExist.
func TestCloseEphemeralListenerRejectsUnknownPort(t *testing.T) {
	mod, _ := serverRunModule()

	err := mod.CloseEphemeralListener(40000)
	if !errors.Is(err, tcpmod.ErrEphemeralListenerNotExist) {
		t.Fatalf("close returned %v; want %v", err, tcpmod.ErrEphemeralListenerNotExist)
	}
}

// TestCloseEphemeralListenerStopsListener pins that closing a created listener
// closes its Done and removes it from the map.
func TestCloseEphemeralListenerStopsListener(t *testing.T) {
	mod, _ := serverRunModule()

	if err := mod.CreateEphemeralListener(ephemeralListenerContext(t), 0, ephemeralListenerHandler); err != nil {
		t.Fatalf("create: %v", err)
	}

	listener, ok := mod.ephemeralListeners.Get(0)
	if !ok {
		t.Fatal("create registered no listener")
	}
	srv, ok := listener.(*Server)
	if !ok {
		t.Fatalf("registered %T; want *Server", listener)
	}

	if err := mod.CloseEphemeralListener(0); err != nil {
		t.Fatalf("close: %v", err)
	}

	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed after CloseEphemeralListener")
	}

	if n := mod.ephemeralListeners.Len(); n != 0 {
		t.Fatalf("holds %d ephemeral listeners after close; want none", n)
	}
}
