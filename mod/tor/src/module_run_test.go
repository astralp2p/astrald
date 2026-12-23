package tor

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// runModule loads a module for Run with a control socket and onion target in a fresh directory,
// and a stored tor.key so that starting the service asks Tor for no new key.
func runModule(t *testing.T, config string) (*Module, string) {
	t.Helper()

	dir := socketDir(t)
	controlPath := filepath.Join(dir, "control")
	targetPath := filepath.Join(dir, "onion.sock")

	mod := loadModule(t, "control_addr: unix:"+controlPath+"\nonion_target: unix:"+targetPath+"\n"+config)
	mod.assets = &keyAssets{data: generatedKeyBytes()}
	mod.node = testNode{id: astral.GenerateIdentity()}
	mod.log = &log.Logger{}

	return mod, controlPath
}

// startRun runs mod until the returned cancel is called, and returns Run's result on done.
func startRun(mod *Module) (cancel context.CancelFunc, done <-chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- mod.Run(astral.NewContext(ctx)) }()

	return cancel, result
}

func receiveRunResult(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
		return nil
	}
}

// TestString pins the module name.
func TestString(t *testing.T) {
	if got := (&Module{}).String(); got != "tor" {
		t.Errorf("String() = %q, want %q", got, "tor")
	}
}

// TestRunWithListenOffReturnsWhenContextEnds: with the default config, Run stores listen=false and
// returns nil once its context ends.
func TestRunWithListenOffReturnsWhenContextEnds(t *testing.T) {
	mod, _ := runModule(t, "")

	cancel, done := startRun(mod)
	cancel()

	if err := receiveRunResult(t, done); err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertFlag(t, "listen", mod.settings.Listen.Get(), false)
}

// TestRunStopsRunningServiceWhenListenIsOff: Run applies the stored listen=false to the service,
// so a running onion service loses its control connection and Run opens no other one.
func TestRunStopsRunningServiceWhenListenIsOff(t *testing.T) {
	mod, controlPath := runModule(t, "")
	st := startScriptedTor(t, controlPath, "NULL", "")

	// why: a negative check right after Run starts would race with the listen follower, so the
	// service runs first and the control connection closing is the follower's observable effect.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	mod.server.Run(ctx, mod.startServer)
	waitAddOnion(t, st)

	cancel, done := startRun(mod)
	defer cancel()

	select {
	case <-st.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the control connection stayed open after Run applied listen=false")
	}

	cancel()
	if err := receiveRunResult(t, done); err != nil {
		t.Fatalf("Run: %v", err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.conns) != 1 {
		t.Errorf("Tor control port got %d connections, want 1", len(st.conns))
	}
}

// TestRunStopsServiceWhenListenTurnsOff: setting listen to false while Run is active closes the
// control connection of the running onion service.
func TestRunStopsServiceWhenListenTurnsOff(t *testing.T) {
	mod, controlPath := runModule(t, "listen: true\n")
	st := startScriptedTor(t, controlPath, "NULL", "")

	cancel, done := startRun(mod)
	defer cancel()
	waitAddOnion(t, st)

	off := astral.Bool(false)
	if err := mod.settings.Listen.Set(astral.NewContext(nil), &off); err != nil {
		t.Fatalf("Set listen: %v", err)
	}

	select {
	case <-st.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the control connection stayed open after listen was turned off")
	}

	cancel()
	if err := receiveRunResult(t, done); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func waitAddOnion(t *testing.T, st *scriptedTor) {
	t.Helper()

	select {
	case <-st.added:
	case <-time.After(5 * time.Second):
		t.Fatal("the onion service was not registered")
	}
}

// TestRunRegistersOnionServiceWhenListenIsOn: with listen on, Run registers the onion service with
// the stored key, and closes the control connection when its context ends.
func TestRunRegistersOnionServiceWhenListenIsOn(t *testing.T) {
	mod, controlPath := runModule(t, "listen: true\n")
	st := startScriptedTor(t, controlPath, "NULL", "")

	cancel, done := startRun(mod)
	defer cancel()

	select {
	case line := <-st.added:
		if want := "ADD_ONION ED25519-V3:"; !strings.HasPrefix(line, want) {
			t.Errorf("ADD_ONION line = %q, want one that starts with %q", line, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the onion service was not registered")
	}

	cancel()

	if err := receiveRunResult(t, done); err != nil {
		t.Fatalf("Run: %v", err)
	}
	select {
	case <-st.closed:
	case <-time.After(5 * time.Second):
		t.Error("the control connection stayed open after the context ended")
	}
}

// rejectingNode is a tree node that holds a nil value and refuses every Set.
//
// why: the embedded nil interface satisfies tree.Node without implementing it, so any method
// other than Get and Set panics.
type rejectingNode struct {
	tree.Node
	err error
}

func (n rejectingNode) Get(*astral.Context, bool) (<-chan astral.Object, error) {
	out := make(chan astral.Object, 1)
	out <- &astral.Nil{}
	close(out)
	return out, nil
}

func (n rejectingNode) Set(*astral.Context, astral.Object) error { return n.err }

// TestRunReturnsSettingsError: Run returns the error of a settings write and never waits for its
// context.
func TestRunReturnsSettingsError(t *testing.T) {
	errSet := errors.New("tree is read-only")
	mod, _ := runModule(t, "")

	listen := &tree.Value[*astral.Bool]{NoLocal: true}
	if err := listen.Bind(astral.NewContext(nil), rejectingNode{err: errSet}); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	mod.settings.Listen = listen

	_, done := startRun(mod)

	if err := receiveRunResult(t, done); !errors.Is(err, errSet) {
		t.Fatalf("Run error = %v, want %v", err, errSet)
	}
}
