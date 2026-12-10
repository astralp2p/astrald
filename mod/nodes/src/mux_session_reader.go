package nodes

import (
	"errors"
	"io"
	"sync"

	"github.com/astralp2p/astrald/mod/nodes"
)

var _ io.ReadCloser = &muxSessionReader{}

// muxSessionReader wraps InputBuffer with blocking reads, pause/resume, and buffer
// swapping for migration. Queued next buffer takes over after the current one drains.
type muxSessionReader struct {
	cond       *sync.Cond
	paused     bool
	buf        *InputBuffer
	nextBuffer *InputBuffer
}

func newSessionReader(buf *InputBuffer) *muxSessionReader {
	r := &muxSessionReader{buf: buf}
	r.cond = sync.NewCond(&sync.Mutex{})
	return r
}

func (r *muxSessionReader) Buf() *InputBuffer {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	return r.buf
}

func (r *muxSessionReader) Close() error {
	r.cond.L.Lock()
	buf := r.buf
	nextBuffer := r.nextBuffer
	r.nextBuffer = nil
	r.paused = false
	r.cond.Broadcast()
	r.cond.L.Unlock()

	if buf != nil {
		_ = buf.Close()
	}
	if nextBuffer != nil {
		_ = nextBuffer.Close()
	}

	return nil
}

// Push appends to the current buffer, falling through to the queued next buffer if the current one is already closed (mid-migration).
func (r *muxSessionReader) Push(p []byte) error {
	r.cond.L.Lock()
	buf := r.buf
	next := r.nextBuffer
	r.cond.L.Unlock()

	err := buf.Push(p)
	if err == nodes.ErrBufferClosed && next != nil {
		return next.Push(p)
	}
	return err
}

func (r *muxSessionReader) SetNextBuffer(buf *InputBuffer) {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	r.nextBuffer = buf
}

func (r *muxSessionReader) Pause() {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	r.paused = true
	r.cond.Broadcast()
}

func (r *muxSessionReader) Resume() {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	r.paused = false
	r.cond.Broadcast()
}

// Advance closes the current buffer and, once it has drained, promotes the queued next buffer; no-op if none is queued.
func (r *muxSessionReader) Advance() {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	if r.nextBuffer == nil {
		return
	}
	_ = r.buf.Close()
	if r.buf.IsEmpty() {
		r.buf = r.nextBuffer
		r.nextBuffer = nil
		r.cond.Broadcast()
	}
}

// Read blocks while paused or empty, transparently switching to the next buffer at EOF, so migration is invisible to the caller.
// why no lock across the buffer read: the read sends the peer its credit,
// which waits on the link, and the link's read loop takes the lock to push
// the next chunk (Push) and to promote the next buffer (Advance).
func (r *muxSessionReader) Read(p []byte) (n int, err error) {
	for {
		buf := r.current()
		n, err := buf.Read(p)
		switch {
		case err == nil:
			return n, nil
		case err == io.EOF:
			if r.promote(buf) {
				continue
			}
			return n, err
		default:
			var emptyErr *ErrBufferEmpty
			if errors.As(err, &emptyErr) {
				<-emptyErr.Wait()
				continue
			}
			return n, err
		}
	}
}

// current waits while the reader is paused and returns its buffer.
func (r *muxSessionReader) current() *InputBuffer {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	for r.paused {
		r.cond.Wait()
	}
	return r.buf
}

// promote makes the queued next buffer current in place of drained, a buffer at EOF; it reports whether a buffer other than drained is now current.
func (r *muxSessionReader) promote(drained *InputBuffer) bool {
	r.cond.L.Lock()
	defer r.cond.L.Unlock()
	if r.buf != drained {
		return true
	}
	if r.nextBuffer == nil {
		return false
	}
	r.buf = r.nextBuffer
	r.nextBuffer = nil
	return true
}
