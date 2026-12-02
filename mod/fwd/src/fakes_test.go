package fwd

import (
	"bytes"
	"io"
	"sync"
	"sync/atomic"

	"github.com/astralp2p/astral-go/astral"
)

// note: recordingRouterCall is one RouteQuery call seen by recordingRouter.
type recordingRouterCall struct {
	query *astral.InFlightQuery
	w     io.WriteCloser
}

// note: recordingRouter records every RouteQuery call and returns a fixed writer or error.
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
	if r.err != nil {
		return nil, r.err
	}
	return r.result, nil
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
