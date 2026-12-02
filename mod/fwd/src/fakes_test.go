package fwd

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// note: recordingRouterCall is one RouteQuery call seen by recordingRouter.
type recordingRouterCall struct {
	query *astral.InFlightQuery
	w     io.WriteCloser
}

// note: recordingRouter records every RouteQuery call and returns its configured writer and error unchanged.
type recordingRouter struct {
	result io.WriteCloser
	err    error
	mu     sync.Mutex
	calls  []recordingRouterCall
}

var _ astral.Router = &recordingRouter{}

func newRecordingRouter(result io.WriteCloser, err error) *recordingRouter {
	return &recordingRouter{result: result, err: err}
}

func (r *recordingRouter) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.calls = append(r.calls, recordingRouterCall{query: q, w: w})
	return r.result, r.err
}

// note: recorded returns a copy, so callers never share the slice with RouteQuery.
func (r *recordingRouter) recorded() []recordingRouterCall {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]recordingRouterCall(nil), r.calls...)
}

// note: recordingWriteCloser records written bytes and closes done on its first Close.
type recordingWriteCloser struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed atomic.Bool
	done   chan struct{}
}

func newRecordingWriteCloser() *recordingWriteCloser {
	return &recordingWriteCloser{done: make(chan struct{})}
}

func (w *recordingWriteCloser) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.Write(p)
}

func (w *recordingWriteCloser) Close() error {
	if w.closed.CompareAndSwap(false, true) {
		close(w.done)
	}
	return nil
}

// note: written returns a copy, so callers never share the buffer with Write.
func (w *recordingWriteCloser) written() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()

	return bytes.Clone(w.buf.Bytes())
}

func (w *recordingWriteCloser) Done() <-chan struct{} {
	return w.done
}

// note: recordingEntryLogger records the text of every log entry and passes it to onEntry when onEntry is set.
// note: LogEntry runs synchronously in the logging goroutine, so onEntry must not block.
type recordingEntryLogger struct {
	mu      sync.Mutex
	lines   []string
	onEntry func(line string)
}

var _ log.EntryLogger = &recordingEntryLogger{}

func (l *recordingEntryLogger) LogEntry(e *log.Entry) {
	var parts []string
	for _, obj := range e.Objects {
		parts = append(parts, fmt.Sprint(obj))
	}
	line := strings.Join(parts, "")

	l.record(line)
	if l.onEntry != nil {
		l.onEntry(line)
	}
}

func (l *recordingEntryLogger) record(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, line)
}

// note: findLines returns a copy of the recorded lines that contain every one of subs.
func (l *recordingEntryLogger) findLines(subs ...string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	var found []string
	for _, line := range l.lines {
		if containsAll(line, subs) {
			found = append(found, line)
		}
	}
	return found
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
