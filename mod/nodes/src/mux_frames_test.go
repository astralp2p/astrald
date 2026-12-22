package nodes

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astrald/mod/nodes/frames"
)

// muxFramesPeer is the far end of a mux built by testMux: it sends frames to the mux and collects the frames the mux sends back.
type muxFramesPeer struct {
	ch       *channel.Channel
	received chan astral.Object
}

// newMuxFramesPeer returns a mux over one end of a pipe and the peer on the other end.
// why a draining goroutine: net.Pipe is unbuffered, so a frame the mux sends must be read before the mux reads the next one.
func newMuxFramesPeer(t *testing.T) (*Mux, *muxFramesPeer) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() {
		a.Close()
		b.Close()
	})
	// note: the deadline bounds every send and receive of the peer, so a stalled mux fails the test instead of hanging it.
	_ = b.SetDeadline(time.Now().Add(effectTimeout))

	m := testMux(t, a, astral.GenerateIdentity(), astral.GenerateIdentity())
	p := &muxFramesPeer{
		ch:       channel.New(b, channel.WithLockedWrites()),
		received: make(chan astral.Object, 16),
	}
	go func() {
		for {
			obj, err := p.ch.Receive()
			if err != nil {
				return
			}
			p.received <- obj
		}
	}()
	return m, p
}

func (p *muxFramesPeer) send(t *testing.T, frame frames.Frame) {
	t.Helper()
	if err := p.ch.Send(frame); err != nil {
		t.Fatalf("send %T: %v", frame, err)
	}
}

func (p *muxFramesPeer) next(t *testing.T) astral.Object {
	t.Helper()
	select {
	case obj := <-p.received:
		return obj
	case <-time.After(effectTimeout):
		t.Fatal("the mux sent no frame")
		return nil
	}
}

// sync returns the frames the mux sent before it answered a ping sent after every earlier frame.
// why a ping: the read loop handles frames in arrival order, so the pong marks the end of the earlier frames' handling.
func (p *muxFramesPeer) sync(t *testing.T) []astral.Object {
	t.Helper()
	nonce := astral.NewNonce()
	p.send(t, &frames.Ping{Nonce: nonce})
	var before []astral.Object
	for {
		obj := p.next(t)
		if f, ok := obj.(*frames.Ping); ok && bool(f.Pong) && f.Nonce == nonce {
			return before
		}
		before = append(before, obj)
	}
}

// requireMuxFramesReset fails unless obj is a Reset for nonce.
func requireMuxFramesReset(t *testing.T, obj astral.Object, nonce astral.Nonce) {
	t.Helper()
	f, ok := obj.(*frames.Reset)
	if !ok {
		t.Fatalf("mux sent %T; want *frames.Reset", obj)
	}
	if f.Nonce != nonce {
		t.Fatalf("mux sent Reset{Nonce: %v}; want Reset{Nonce: %v}", f.Nonce, nonce)
	}
}

// addMuxFramesPlainSession adds to m a session in state whose reader is not a *muxSessionReader.
func addMuxFramesPlainSession(t *testing.T, m *Mux, state int32) *session {
	t.Helper()
	s := newSession(astral.NewNonce(), m.RemoteIdentity(), nil, "test", false)
	if err := s.Setup(io.NopCloser(strings.NewReader("")), nopWriteCloser{}); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := m.addSession(s); err != nil {
		t.Fatalf("addSession: %v", err)
	}
	s.setState(state)
	return s
}

// addMuxFramesSession adds to m a session in state with the mux's own reader and writer.
func addMuxFramesSession(t *testing.T, m *Mux, state int32) (*session, *muxSessionReader) {
	t.Helper()
	s, ok := m.createSession(astral.NewNonce(), m.RemoteIdentity(), nil, "test", true, 0)
	if !ok {
		t.Fatal("createSession failed")
	}
	s.setState(state)
	reader, ok := s.getReader().(*muxSessionReader)
	if !ok {
		t.Fatalf("session reader is %T; want *muxSessionReader", s.getReader())
	}
	return s, reader
}

// requireMuxFramesSession fails unless m holds s in state.
func requireMuxFramesSession(t *testing.T, m *Mux, s *session, state int32) {
	t.Helper()
	if got, ok := m.sessions.Get(s.Nonce); !ok || got != s {
		t.Fatalf("mux holds session %v: %v; want it held", s.Nonce, ok)
	}
	if got := s.getState(); got != state {
		t.Fatalf("session state %v; want %v", got, state)
	}
}

func requireMuxFramesOpenBuffer(t *testing.T, buf *InputBuffer) {
	t.Helper()
	select {
	case <-buf.Closed():
		t.Fatal("input buffer closed; want it open")
	default:
	}
}

// TestHandleDataUnknownNonceSendsReset: a Data frame for a nonce the mux holds no session for is answered with a Reset for that nonce.
func TestHandleDataUnknownNonceSendsReset(t *testing.T) {
	m, peer := newMuxFramesPeer(t)
	nonce := astral.NewNonce()

	peer.send(t, &frames.Data{Nonce: nonce, Payload: []byte("x")})

	requireMuxFramesReset(t, peer.next(t), nonce)
	if n := m.sessions.Len(); n != 0 {
		t.Fatalf("mux holds %v sessions; want none", n)
	}
}

// TestHandleDataRoutingSessionSendsReset: a Data frame for a session still routing is answered with a Reset and leaves the session routing.
func TestHandleDataRoutingSessionSendsReset(t *testing.T) {
	m, peer := newMuxFramesPeer(t)
	s, reader := addMuxFramesSession(t, m, stateRouting)

	peer.send(t, &frames.Data{Nonce: s.Nonce, Payload: []byte("x")})

	requireMuxFramesReset(t, peer.next(t), s.Nonce)
	requireMuxFramesSession(t, m, s, stateRouting)
	if !reader.Buf().IsEmpty() {
		t.Fatal("the payload reached the routing session's input buffer; want it dropped")
	}
}

// TestHandleDataNonMuxReaderKeepsSessionOpen: a Data frame for an open session whose reader is not the mux's own is dropped without a Reset.
func TestHandleDataNonMuxReaderKeepsSessionOpen(t *testing.T) {
	m, peer := newMuxFramesPeer(t)
	s := addMuxFramesPlainSession(t, m, stateOpen)

	peer.send(t, &frames.Data{Nonce: s.Nonce, Payload: []byte("x")})

	if sent := peer.sync(t); len(sent) != 0 {
		t.Fatalf("mux sent %v frames (first %T); want none", len(sent), sent[0])
	}
	requireMuxFramesSession(t, m, s, stateOpen)
}

// TestHandleDataClosedBufferClosesSession: a Data frame for an open session whose input buffer is closed with no next buffer closes the session.
func TestHandleDataClosedBufferClosesSession(t *testing.T) {
	m, peer := newMuxFramesPeer(t)
	s, reader := addMuxFramesSession(t, m, stateOpen)
	reader.Buf().Close()

	peer.send(t, &frames.Data{Nonce: s.Nonce, Payload: []byte("x")})
	peer.sync(t)

	// why a wait: handleData closes the session on its own goroutine.
	waitFor(t, "the session to close", func() bool { return s.getState() == stateClosed })
	waitFor(t, "the mux to drop the session", func() bool {
		_, ok := m.sessions.Get(s.Nonce)
		return !ok
	})
}

// TestHandleMigrateIgnoresIneligibleSessions: a Migrate frame changes nothing for an unknown nonce, an open session, or a migrating session whose reader is not the mux's own.
func TestHandleMigrateIgnoresIneligibleSessions(t *testing.T) {
	t.Run("unknown nonce", func(t *testing.T) {
		m, peer := newMuxFramesPeer(t)

		peer.send(t, &frames.Migrate{Nonce: astral.NewNonce()})

		if sent := peer.sync(t); len(sent) != 0 {
			t.Fatalf("mux sent %v frames (first %T); want none", len(sent), sent[0])
		}
		if n := m.sessions.Len(); n != 0 {
			t.Fatalf("mux holds %v sessions; want none", n)
		}
	})

	t.Run("open session", func(t *testing.T) {
		m, peer := newMuxFramesPeer(t)
		s, reader := addMuxFramesSession(t, m, stateOpen)
		old := reader.Buf()
		next := NewInputBuffer(defaultBufferSize, nil)
		reader.SetNextBuffer(next)

		peer.send(t, &frames.Migrate{Nonce: s.Nonce})
		peer.sync(t)

		requireMuxFramesSession(t, m, s, stateOpen)
		if reader.Buf() != old {
			t.Fatal("the open session's reader switched to the next buffer; want the current buffer kept")
		}
		requireMuxFramesOpenBuffer(t, old)
	})

	t.Run("migrating session with a non-mux reader", func(t *testing.T) {
		m, peer := newMuxFramesPeer(t)
		s := addMuxFramesPlainSession(t, m, stateMigrating)

		peer.send(t, &frames.Migrate{Nonce: s.Nonce})
		peer.sync(t)

		requireMuxFramesSession(t, m, s, stateMigrating)
	})
}

// TestHandleMigratePromotesNextBuffer: a Migrate frame for a migrating session with a queued next buffer and an empty current buffer closes the current buffer and reads from the next one.
func TestHandleMigratePromotesNextBuffer(t *testing.T) {
	m, peer := newMuxFramesPeer(t)
	s, reader := addMuxFramesSession(t, m, stateMigrating)
	old := reader.Buf()
	next := NewInputBuffer(defaultBufferSize, nil)
	reader.SetNextBuffer(next)

	peer.send(t, &frames.Migrate{Nonce: s.Nonce})
	peer.sync(t)

	if reader.Buf() != next {
		t.Fatal("reader kept the old buffer; want the next buffer promoted")
	}
	select {
	case <-old.Closed():
	default:
		t.Fatal("old input buffer is open; want it closed")
	}
	requireMuxFramesOpenBuffer(t, next)
	requireMuxFramesSession(t, m, s, stateMigrating)
}

// TestWaitRouterCancelledContext: waitRouter on a mux with no router returns no router and the context's error once the context is cancelled.
func TestWaitRouterCancelledContext(t *testing.T) {
	m := &Mux{routerSet: make(chan struct{})}
	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	r, err := m.waitRouter(ctx)
	if r != nil {
		t.Fatalf("waitRouter returned router %v; want nil", r)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitRouter err = %v; want %v", err, context.Canceled)
	}
}
