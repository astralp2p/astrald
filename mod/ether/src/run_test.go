package ether

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/ether"
)

// recordLANDiscoveryHook installs a hook that sends each call's argument to the returned channel
// and restores the previous hook when the test ends.
//
// note: the hook is a process global, so a test that calls this never runs in parallel.
func recordLANDiscoveryHook(t *testing.T) <-chan bool {
	t.Helper()

	events := make(chan bool, 4)
	orig := ether.LANDiscoveryHook
	t.Cleanup(func() { ether.LANDiscoveryHook = orig })
	ether.LANDiscoveryHook = func(active bool) { events <- active }

	return events
}

// runModule starts mod.Run in a goroutine and returns its cancel func and the channel of its result.
func runModule(t *testing.T, mod *Module) (cancel func(), result <-chan error) {
	t.Helper()

	ctx, cancelCtx := astral.NewContext(nil).WithCancel()
	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()
	t.Cleanup(cancelCtx)

	return cancelCtx, done
}

func requireRunReturns(t *testing.T, result <-chan error) {
	t.Helper()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

func requireHookEvent(t *testing.T, events <-chan bool, want bool) {
	t.Helper()

	select {
	case got := <-events:
		if got != want {
			t.Fatalf("hook(%v); want hook(%v)", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("hook(%v) was not called", want)
	}
}

// TestRunWithoutASocketNeverCallsTheHook pins that Run is a no-op when LAN discovery is off:
// it returns nil once its context ends and does not touch the platform hook.
func TestRunWithoutASocketNeverCallsTheHook(t *testing.T) {
	events := recordLANDiscoveryHook(t)

	cancel, result := runModule(t, &Module{})
	cancel()
	requireRunReturns(t, result)

	select {
	case active := <-events:
		t.Errorf("hook(%v) was called without a socket", active)
	default:
	}
}

// TestRunHoldsTheHookForTheLifetimeOfTheContext pins that Run calls hook(true) when it starts,
// and hook(false) with the socket already closed once its context ends.
func TestRunHoldsTheHookForTheLifetimeOfTheContext(t *testing.T) {
	events := recordLANDiscoveryHook(t)

	mod := &Module{config: Config{UDPPort: reserveUDPPort(t)}}
	if err := mod.setupSocket(); err != nil {
		t.Fatalf("setupSocket: %v", err)
	}
	t.Cleanup(func() { mod.socket.Close() })

	cancel, result := runModule(t, mod)
	requireHookEvent(t, events, true)

	cancel()
	requireRunReturns(t, result)
	requireHookEvent(t, events, false)

	target := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: mod.config.UDPPort}
	if _, err := mod.socket.WriteTo([]byte("x"), nil, target); !errors.Is(err, net.ErrClosed) {
		t.Errorf("WriteTo after Run = %v; want %v", err, net.ErrClosed)
	}
}

// TestCloseWithoutASocket pins that Close is a no-op when LAN discovery is off.
func TestCloseWithoutASocket(t *testing.T) {
	if err := (&Module{}).Close(); err != nil {
		t.Errorf("Close() = %v; want nil", err)
	}
}
