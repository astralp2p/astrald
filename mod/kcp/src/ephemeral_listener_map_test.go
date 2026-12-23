package kcp

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/kcp"
)

// mapTestModule builds a Module that can create ephemeral listeners: a context
// for the servers to run under and a real logger.
//
// note: CreateEphemeralListener reads mod.ctx and Run logs, and neither has a
// nil guard.
func mapTestModule(t *testing.T) (*Module, func()) {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	return &Module{log: log.New(astral.GenerateIdentity()), ctx: ctx}, cancel
}

// mapTestServer returns the server registered for port.
func mapTestServer(t *testing.T, mod *Module, port astral.Uint16) *Server {
	t.Helper()

	listener, ok := mod.ephemeralListeners.Get(port)
	if !ok {
		t.Fatalf("no ephemeral listener registered on port %v", port)
	}

	srv, ok := listener.(*Server)
	if !ok {
		t.Fatalf("listener on port %v is %T, want *Server", port, listener)
	}

	return srv
}

// awaitMapLen waits for the listener map to reach want entries.
//
// why: the entry is deleted by the goroutine that ran the server, after Run
// returns, and nothing signals that deletion, so the wait polls under a bound.
func awaitMapLen(t *testing.T, mod *Module, want int) {
	t.Helper()

	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()

	for mod.ephemeralListeners.Len() != want {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("listener map holds %d entries, want %d", mod.ephemeralListeners.Len(), want)
		}
	}
}

// awaitClosed fails the test unless srv reports Done within the bound.
func awaitClosed(t *testing.T, srv *Server) {
	t.Helper()

	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server was not closed")
	}
}

// TestCreateEphemeralListenerRefusesRegisteredPort pins that a port holds one
// listener. A second create must not replace the first, which would orphan a
// bound socket nobody can close.
func TestCreateEphemeralListenerRefusesRegisteredPort(t *testing.T) {
	mod, _ := mapTestModule(t)
	port := astral.Uint16(reserveUDPPort(t))

	if err := mod.CreateEphemeralListener(port); err != nil {
		t.Fatalf("first create: %v", err)
	}
	first := mapTestServer(t, mod, port)

	err := mod.CreateEphemeralListener(port)
	if !errors.Is(err, kcp.ErrEphemeralListenerExists) {
		t.Fatalf("second create: got %v, want %v", err, kcp.ErrEphemeralListenerExists)
	}

	if got := mapTestServer(t, mod, port); got != first {
		t.Error("second create replaced the registered listener")
	}
	if mod.ephemeralListeners.Len() != 1 {
		t.Errorf("map holds %d entries, want 1", mod.ephemeralListeners.Len())
	}

	if err := mod.CloseEphemeralListener(port); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// TestCreateEphemeralListenerStopsWithModuleContext pins that cancelling the
// module context closes the listener and drops its map entry, so a node
// shutdown leaves no bound port and no stale entry.
func TestCreateEphemeralListenerStopsWithModuleContext(t *testing.T) {
	mod, cancel := mapTestModule(t)
	port := astral.Uint16(reserveUDPPort(t))

	if err := mod.CreateEphemeralListener(port); err != nil {
		t.Fatalf("create: %v", err)
	}
	srv := mapTestServer(t, mod, port)

	cancel()

	awaitClosed(t, srv)
	awaitMapLen(t, mod, 0)
}

// TestCloseEphemeralListenerRefusesUnknownPort pins the error for a port that
// has no listener.
func TestCloseEphemeralListenerRefusesUnknownPort(t *testing.T) {
	mod, _ := mapTestModule(t)

	err := mod.CloseEphemeralListener(4242)
	if !errors.Is(err, kcp.ErrEphemeralListenerNotExist) {
		t.Fatalf("got %v, want %v", err, kcp.ErrEphemeralListenerNotExist)
	}
}

// TestCloseEphemeralListenerClosesRegisteredListener pins that a close stops the
// listener and removes it from the map, and that the port can be created again.
func TestCloseEphemeralListenerClosesRegisteredListener(t *testing.T) {
	mod, _ := mapTestModule(t)
	port := astral.Uint16(reserveUDPPort(t))

	if err := mod.CreateEphemeralListener(port); err != nil {
		t.Fatalf("create: %v", err)
	}
	srv := mapTestServer(t, mod, port)

	if err := mod.CloseEphemeralListener(port); err != nil {
		t.Fatalf("close: %v", err)
	}

	awaitClosed(t, srv)
	if mod.ephemeralListeners.Len() != 0 {
		t.Errorf("map holds %d entries after close, want 0", mod.ephemeralListeners.Len())
	}

	if err := mod.CloseEphemeralListener(port); !errors.Is(err, kcp.ErrEphemeralListenerNotExist) {
		t.Errorf("second close: got %v, want %v", err, kcp.ErrEphemeralListenerNotExist)
	}
}
