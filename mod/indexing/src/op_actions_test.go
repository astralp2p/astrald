package indexing

import (
	"bytes"
	"io"
	"sync"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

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
}

func (a *recordingAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.actions = append(a.actions, action)
	return a.verdict
}

func (a *recordingAuth) recorded() []authapi.Authorizable {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]authapi.Authorizable(nil), a.actions...)
}

// recordingWriter is the caller's end of the connection; it keeps the bytes the
// op wrote and closes when the op ends.
type recordingWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed chan struct{}
	once   sync.Once
}

func newRecordingWriter() *recordingWriter { return &recordingWriter{closed: make(chan struct{})} }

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

// TestEnableRepoAsksManageIndexing: the op that changes which repositories the
// node indexes asks ManageIndexingAction for its repository before it acts, and
// a refusal ends it. The module is a bare struct, so an op that reached past the
// refusal would panic on a nil field.
func TestEnableRepoAsksManageIndexing(t *testing.T) {
	caller := astral.GenerateIdentity()
	authority := &recordingAuth{verdict: false}
	mod := &Module{Deps: Deps{Auth: authority}}
	w := newRecordingWriter()

	if err := route(t, mod.OpEnableRepo, caller, "indexing.enable_repo?repo=local", w); err != nil {
		t.Fatalf("route: %v", err)
	}
	if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("made %d authorization calls; want 1", len(actions))
	}
	action, ok := actions[0].(*indexing.ManageIndexingAction)
	switch {
	case !ok:
		t.Fatalf("asked %q; want %q", actions[0].ObjectType(), indexing.ManageIndexingAction{}.ObjectType())
	case !action.Actor().IsEqual(caller):
		t.Fatalf("asked for %v; want the caller %v", action.Actor(), caller)
	case action.Repo != "local":
		t.Fatalf("asked for repo %q; want local", action.Repo)
	}
}
