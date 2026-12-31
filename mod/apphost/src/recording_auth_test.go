package apphost

import (
	"bytes"
	"io"
	"sync"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// Fixtures shared by the per-action authorization tables in this package.

// recordingAuth answers every Authorize call with `verdict` and keeps the actions
// it was asked about.
//
// why: the embedded nil interface satisfies authmod.Module without implementing
// it. Any method other than Authorize panics, which is the assertion that an op's
// refusal path touches nothing else in the auth module.
type recordingAuth struct {
	authmod.Module
	verdict bool

	mu      sync.Mutex
	actions []authapi.Authorizable
	// local records, per call, whether its context carried the mark of a
	// local query (authmod.IsLocalQuery).
	local []bool
}

func (a *recordingAuth) Authorize(ctx *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
	a.local = append(a.local, authmod.IsLocalQuery(ctx))
	return a.verdict
}

// localQuery reports whether the context of call i carried the local query mark.
func (a *recordingAuth) localQuery(i int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.local[i]
}

func (a *recordingAuth) recorded() []authapi.Authorizable {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]authapi.Authorizable(nil), a.actions...)
}

// recordingWriter is the caller's end of the connection. Bytes reaching it mean
// the op accepted the query and answered it.
type recordingWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed chan struct{}
	once   sync.Once
}

func newRecordingWriter() *recordingWriter {
	return &recordingWriter{closed: make(chan struct{})}
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *recordingWriter) Close() error {
	w.once.Do(func() { close(w.closed) })
	return nil
}

func (w *recordingWriter) written() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Len()
}

// refusal waits for the op to close the connection and returns the text of the
// error_message it answered.
func (w *recordingWriter) refusal(t *testing.T) string {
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
	msg, ok := obj.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("the op answered %v; want an error_message", obj)
	}
	return msg.Error()
}

// route dispatches one query to one op and returns the router's verdict once the
// op has resolved it.
func route(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	_, err = op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	return err
}

// routeOpen dispatches one query to one op and returns the requester's write
// side, which the caller closes to end (or half-close) the requester's side.
// note: the query's context lives until the test ends, so the op can stream a
// reply after routing returns.
func routeOpen(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) io.WriteCloser {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)

	target, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return target
}
