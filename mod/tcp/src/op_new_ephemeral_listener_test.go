package tcp

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// opNewEphemeralListenerModule returns a module whose auth admits every caller.
func opNewEphemeralListenerModule() *Module {
	mod, _ := serverRunModule()
	mod.Deps = Deps{Auth: &recordingAuth{verdict: true}}
	return mod
}

// opNewEphemeralListenerAnswer waits for the op to close the connection and
// decodes the one object it answered.
func opNewEphemeralListenerAnswer(t *testing.T, w *recordingWriter) astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	obj, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	if err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	return obj
}

// TestOpNewEphemeralListenerOpensListener pins that an authorized caller gets an
// Ack and the module registers a listener on the requested port.
//
// note: port 0 binds an OS-chosen port, so Run never fails to listen and the
// map entry stays until the cleanup closes it.
// why: the router hands the op a detached context, so the listener outlives
// route() and only CloseEphemeralListener stops it.
func TestOpNewEphemeralListenerOpensListener(t *testing.T) {
	mod := opNewEphemeralListenerModule()
	w := newRecordingWriter()
	t.Cleanup(func() { mod.CloseEphemeralListener(0) })

	err := route(t, mod.OpNewEphemeralListener, astral.GenerateIdentity(), "tcp.new_ephemeral_listener?port=0", w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if obj := opNewEphemeralListenerAnswer(t, w); obj.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("the op answered %v; want an ack", obj)
	}

	if _, ok := mod.ephemeralListeners.Get(0); !ok {
		t.Fatal("no ephemeral listener registered on port 0")
	}
}

// TestOpNewEphemeralListenerRefusesTakenPort pins that a port already in the
// listener map is answered with an error_message naming the conflict.
func TestOpNewEphemeralListenerRefusesTakenPort(t *testing.T) {
	mod := opNewEphemeralListenerModule()
	existing := NewServer(mod, 40000, ephemeralListenerHandler)
	mod.ephemeralListeners.Set(40000, existing)
	w := newRecordingWriter()

	err := route(t, mod.OpNewEphemeralListener, astral.GenerateIdentity(), "tcp.new_ephemeral_listener?port=40000", w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if got := w.refusal(t); !strings.Contains(got, "ephemeral listener already exists") {
		t.Fatalf("answered %q; want an error containing %q", got, "ephemeral listener already exists")
	}

	if listener, _ := mod.ephemeralListeners.Get(40000); listener != existing {
		t.Fatal("the refused request replaced the registered listener")
	}
}
