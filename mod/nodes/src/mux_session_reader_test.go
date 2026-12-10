package nodes

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/nodes/frames"
)

type readResult struct {
	data string
	err  error
}

// note: the reader is closed on cleanup, which releases a Read left blocked by a failed test.
func newTestSessionReader(t *testing.T, buf *InputBuffer) *muxSessionReader {
	t.Helper()
	r := newSessionReader(buf)
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func startRead(r *muxSessionReader) <-chan readResult {
	ch := make(chan readResult, 1)
	go func() {
		p := make([]byte, 16)
		n, err := r.Read(p)
		ch <- readResult{string(p[:n]), err}
	}()
	return ch
}

func requireReadBlocked(t *testing.T, ch <-chan readResult) {
	t.Helper()
	select {
	case res := <-ch:
		t.Fatalf("Read returned (%q, %v); want it to block", res.data, res.err)
	case <-time.After(blockWindow):
	}
}

func awaitRead(t *testing.T, ch <-chan readResult) readResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(bufferWaitTimeout):
		t.Fatalf("Read still blocked after %v; want it to return", bufferWaitTimeout)
		return readResult{}
	}
}

func readString(t *testing.T, r *muxSessionReader) string {
	t.Helper()
	res := awaitRead(t, startRead(r))
	if res.err != nil {
		t.Fatalf("Read = (%q, %v); want nil error", res.data, res.err)
	}
	return res.data
}

func TestSessionReaderAdvanceKeepsOldDataFirst(t *testing.T) {
	a, b := NewInputBuffer(16, nil), NewInputBuffer(16, nil)
	r := newTestSessionReader(t, a)

	if err := a.Push([]byte("old")); err != nil {
		t.Fatalf("a.Push(old) = %v; want nil", err)
	}
	r.SetNextBuffer(b)
	r.Advance()

	if r.Buf() != a {
		t.Fatal("Buf() after Advance with undrained data is not the old buffer")
	}
	if !isClosed(a.Closed()) {
		t.Fatal("old buffer open after Advance; want closed")
	}

	if err := r.Push([]byte("new")); err != nil {
		t.Fatalf("Push after Advance = %v; want nil (routed to the next buffer)", err)
	}

	for _, want := range []string{"old", "new"} {
		if got := readString(t, r); got != want {
			t.Fatalf("Read = %q; want %q", got, want)
		}
	}
	if r.Buf() != b {
		t.Fatal("Buf() after draining the old buffer is not the next buffer")
	}
}

func TestSessionReaderAdvanceEmptySwitchesAtOnce(t *testing.T) {
	a, b := NewInputBuffer(16, nil), NewInputBuffer(16, nil)
	r := newTestSessionReader(t, a)

	r.SetNextBuffer(b)
	r.Advance()

	if r.Buf() != b {
		t.Fatal("Buf() after Advance on an empty buffer is not the next buffer")
	}
}

func TestSessionReaderAdvanceWithoutNextBuffer(t *testing.T) {
	a := NewInputBuffer(16, nil)
	r := newTestSessionReader(t, a)

	r.Advance()

	if r.Buf() != a {
		t.Fatal("Buf() changed after Advance with no next buffer")
	}
	if isClosed(a.Closed()) {
		t.Fatal("buffer closed by Advance with no next buffer; want open")
	}
	if err := r.Push([]byte("abc")); err != nil {
		t.Fatalf("Push = %v; want nil", err)
	}
	if a.IsEmpty() {
		t.Fatal("current buffer empty after Push; want the pushed bytes")
	}
}

func TestSessionReaderReadWaitsForPush(t *testing.T) {
	r := newTestSessionReader(t, NewInputBuffer(16, nil))

	res := startRead(r)
	requireReadBlocked(t, res)

	if err := r.Push([]byte("late")); err != nil {
		t.Fatalf("Push = %v; want nil", err)
	}

	if got := awaitRead(t, res); got.data != "late" || got.err != nil {
		t.Fatalf("Read = (%q, %v); want (\"late\", nil)", got.data, got.err)
	}
}

func TestSessionReaderPauseBlocksBufferedData(t *testing.T) {
	r := newTestSessionReader(t, NewInputBuffer(16, nil))
	if err := r.Push([]byte("abc")); err != nil {
		t.Fatalf("Push = %v; want nil", err)
	}
	r.Pause()

	res := startRead(r)
	requireReadBlocked(t, res)

	r.Resume()

	if got := awaitRead(t, res); got.data != "abc" || got.err != nil {
		t.Fatalf("Read after Resume = (%q, %v); want (\"abc\", nil)", got.data, got.err)
	}
}

func TestSessionReaderCloseReleasesPausedRead(t *testing.T) {
	r := newTestSessionReader(t, NewInputBuffer(16, nil))
	r.Pause()

	res := startRead(r)
	requireReadBlocked(t, res)

	if err := r.Close(); err != nil {
		t.Fatalf("Close() = %v; want nil", err)
	}

	if got := awaitRead(t, res); got.data != "" || got.err != io.EOF {
		t.Fatalf("Read after Close = (%q, %v); want (\"\", EOF)", got.data, got.err)
	}
	if err := r.Push([]byte("abc")); !errors.Is(err, nodes.ErrBufferClosed) {
		t.Fatalf("Push after Close = %v; want %v", err, nodes.ErrBufferClosed)
	}
}

// TestSessionReaderTakesDataWhileCreditWaitsOnLink: while a Read sends the
// peer its credit and that send waits on the link, the link's read loop pushes
// the next Data frame and closes the reader without waiting for the send.
// why: see TestSessionWriterTakesCreditWhileWriteWaitsOnLink.
func TestSessionReaderTakesDataWhileCreditWaitsOnLink(t *testing.T) {
	link := newLinkWrite()
	defer link.end()
	r := newTestSessionReader(t, NewInputBuffer(16, func(int) { _ = link.write(nil) }))
	if err := r.Push([]byte("abc")); err != nil {
		t.Fatalf("Push = %v; want nil", err)
	}
	res := startRead(r)
	<-link.started

	returnsAt(t, "Push", func() {
		if err := r.Push([]byte("def")); err != nil {
			t.Errorf("Push = %v; want nil", err)
		}
	})
	returnsAt(t, "Close", func() { _ = r.Close() })

	link.end()
	if got := awaitRead(t, res); got.data != "abc" || got.err != nil {
		t.Fatalf("Read = (%q, %v); want (\"abc\", nil)", got.data, got.err)
	}
}

// TestDroppedDataChunkEndsTheStream: a Data chunk that overflows a session's
// input buffer is dropped, and a smaller chunk that follows at once, after the
// app read some bytes, is dropped too. The app reads the bytes buffered before
// the dropped chunk, then EOF, and never a stream with a gap.
func TestDroppedDataChunkEndsTheStream(t *testing.T) {
	local, remote := net.Pipe()
	t.Cleanup(func() { local.Close(); remote.Close() })
	// why: the mux writes a Reset and nothing reads the peer's end otherwise.
	go io.Copy(io.Discard, remote)

	localID, remoteID := astral.GenerateIdentity(), astral.GenerateIdentity()
	m := testMux(t, local, localID, remoteID)
	nonce := astral.NewNonce()
	sess, ok := m.createSession(nonce, remoteID, remoteID, "test", false, defaultBufferSize)
	if !ok {
		t.Fatal("create session")
	}
	reader := newSessionReader(NewInputBuffer(16, nil))
	if err := sess.Setup(reader, sess.getWriter()); err != nil {
		t.Fatalf("set up the session: %v", err)
	}
	sess.setState(stateOpen)

	m.handleData(&frames.Data{Nonce: nonce, Payload: []byte("0123456789abcdef")})
	m.handleData(&frames.Data{Nonce: nonce, Payload: []byte("X")})
	head := make([]byte, 4)
	if n, err := reader.Read(head); err != nil || string(head[:n]) != "0123" {
		t.Fatalf("first read (%q, %v); want %q", head[:n], err, "0123")
	}
	m.handleData(&frames.Data{Nonce: nonce, Payload: []byte("YZ")})

	rest := make(chan readResult, 1)
	go func() {
		b, err := io.ReadAll(reader)
		rest <- readResult{string(b), err}
	}()
	select {
	case res := <-rest:
		if res.err != nil || res.data != "456789abcdef" {
			t.Fatalf("the app read (%q, %v) after the dropped chunk; want %q, then EOF", res.data, res.err, "456789abcdef")
		}
	case <-time.After(effectTimeout):
		t.Fatal("the stream never ended after the dropped chunk")
	}
}
