package nodes

import (
	"errors"
	"io"
	"sync"
)

var _ io.WriteCloser = &muxSessionWriter{}

// muxSessionWriter wraps OutputBuffer with blocking writes, pause/resume, and buffer
// hot-swapping for migration. SwapBuf replaces the buffer atomically.
// why busy, not the lock, across a buffer write: the write waits on the link,
// and the link's read loop takes the lock to grant credit (Grow) and to close
// the writer for the peer's Reset (PeerClose). A read loop that waits on a write
// stops reading for its peer, and two kcp ends then wait on each other until
// the write watchdog closes the link (e2e swarm-apps-talk, kcp phase).
type muxSessionWriter struct {
	cond   *sync.Cond // guards the fields below; never held across a link write
	closed bool
	paused bool
	busy   bool // a Write is writing to buf
	buf    *OutputBuffer
	reset  func() // sends Reset frame on current link
}

func newSessionWriter(buf *OutputBuffer, reset func()) *muxSessionWriter {
	w := &muxSessionWriter{buf: buf, reset: reset}
	w.cond = sync.NewCond(&sync.Mutex{})
	return w
}

func (w *muxSessionWriter) Buf() *OutputBuffer {
	w.cond.L.Lock()
	defer w.cond.L.Unlock()
	return w.buf
}

// SwapBuf installs a new buffer and reset func for the new link, closing the old buffer.
func (w *muxSessionWriter) SwapBuf(buf *OutputBuffer, reset func()) {
	w.cond.L.Lock()
	old := w.buf
	w.buf = buf
	w.reset = reset
	w.cond.L.Unlock()
	if old != nil {
		old.Close()
	}
}

// Close stops new writes, waits for a Write in flight, sends a Reset frame to the peer and closes the buffer; idempotent. Use PeerClose to skip the Reset.
// why the wait: no data frame of the session follows its Reset.
func (w *muxSessionWriter) Close() error {
	w.cond.L.Lock()
	if w.closed {
		w.cond.L.Unlock()
		return nil
	}
	w.closed = true
	w.cond.Broadcast()
	for w.busy {
		w.cond.Wait()
	}
	reset := w.reset
	buf := w.buf
	w.cond.L.Unlock()
	if reset != nil {
		reset()
	}
	buf.Close()
	return nil
}

// PeerClose closes the writer without sending a Reset frame and without waiting for a Write in flight.
func (w *muxSessionWriter) PeerClose() error {
	w.cond.L.Lock()
	if w.closed {
		w.cond.L.Unlock()
		return nil
	}
	w.closed = true
	buf := w.buf
	w.cond.Broadcast()
	w.cond.L.Unlock()
	buf.Close()
	return nil
}

func (w *muxSessionWriter) Grow(n int) {
	w.cond.L.Lock()
	buf := w.buf
	w.cond.L.Unlock()
	buf.Grow(n)
}

// Pause stops new writes and returns once no Write is in flight.
// why the wait: the migrate frame on the old link follows the session's last data frame there.
func (w *muxSessionWriter) Pause() {
	w.cond.L.Lock()
	defer w.cond.L.Unlock()
	w.paused = true
	for w.busy {
		w.cond.Wait()
	}
}

func (w *muxSessionWriter) Resume() {
	w.cond.L.Lock()
	defer w.cond.L.Unlock()
	w.paused = false
	w.cond.Broadcast()
}

// Write blocks while paused or while another Write is in flight, and retries when the buffer runs out of flow-control credit, until all of p is written or the writer closes.
func (w *muxSessionWriter) Write(p []byte) (int, error) {
	total := 0

	for len(p) > 0 {
		buf, err := w.begin()
		if err != nil {
			return total, err
		}
		n, err := buf.Write(p)
		w.end()

		if err != nil {
			var emptyErr *ErrBufferEmpty
			if errors.As(err, &emptyErr) {
				<-emptyErr.Wait()
				continue
			}
			return total, err
		}

		total += n
		p = p[n:]
	}

	return total, nil
}

// begin waits until the writer is neither paused nor busy, marks it busy and returns its buffer; io.ErrClosedPipe once it is closed.
func (w *muxSessionWriter) begin() (*OutputBuffer, error) {
	w.cond.L.Lock()
	defer w.cond.L.Unlock()
	for (w.paused || w.busy) && !w.closed {
		w.cond.Wait()
	}
	if w.closed {
		return nil, io.ErrClosedPipe
	}
	w.busy = true
	return w.buf, nil
}

// end clears the busy mark begin set and wakes the writers, Pause and Close that wait for it.
func (w *muxSessionWriter) end() {
	w.cond.L.Lock()
	defer w.cond.L.Unlock()
	w.busy = false
	w.cond.Broadcast()
}
