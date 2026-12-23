package mobile

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
)

func TestLookupQueryHandler(t *testing.T) {
	n := NewNode()

	exact := &testHandler{}
	proto := &testHandler{}
	sub := &testHandler{}

	n.AddQueryHandler("player.play", exact)
	n.AddQueryHandler("player.", proto)
	n.AddQueryHandler("player.queue.", sub)

	if n.lookupQueryHandler("player.play") != exact {
		t.Fatal("exact name must win over prefix")
	}
	if n.lookupQueryHandler("player.pause") != proto {
		t.Fatal("prefix must match unregistered names")
	}
	if n.lookupQueryHandler("player.queue.add") != sub {
		t.Fatal("longest prefix must win")
	}
	if n.lookupQueryHandler("other.op") != nil {
		t.Fatal("unrelated names must not match")
	}

	n.RemoveQueryHandler("player.")
	if n.lookupQueryHandler("player.pause") != nil {
		t.Fatal("removed prefix must not match")
	}
}

func TestInboundQueryResolvesOnce(t *testing.T) {
	q := astral.Launch(&astral.Query{QueryString: "test.op"})
	iq := newInboundQuery(q, nopWriteCloser{})

	conn := iq.Accept()
	if conn == nil {
		t.Fatal("first Accept must succeed")
	}
	if iq.Accept() != nil {
		t.Fatal("second Accept must fail")
	}
	iq.Reject() // must be a no-op, not a panic/blocked send
}

func TestHandlerRouterEndToEnd(t *testing.T) {
	id := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))

	cnode, err := core.NewNode(id, nil)
	if err != nil {
		t.Fatal(err)
	}

	n := NewNode()
	handler := &testHandler{
		serve: func(iq *InboundQuery) {
			if iq.Query() != "player.play?index=2" {
				t.Errorf("query = %q", iq.Query())
			}
			conn := iq.Accept()
			if conn == nil {
				t.Error("accept failed")
				return
			}
			conn.Write([]byte("response"))
			conn.Close()
		},
	}
	n.AddQueryHandler("player.", handler)

	router := &handlerRouter{node: n, cnode: cnode}

	out := &closeSignalWriter{closed: make(chan struct{})}
	q := astral.Launch(&astral.Query{
		Caller:      id,
		Target:      id,
		QueryString: "player.play?index=2",
	})

	ctx := astral.NewContext(nil)
	w, err := router.RouteQuery(ctx, q, out)
	if err != nil {
		t.Fatalf("RouteQuery: %v", err)
	}
	w.Close()

	select {
	case <-out.closed:
	case <-time.After(time.Second):
		t.Fatal("the handler never closed the caller's writer")
	}
	if out.String() != "response" {
		t.Fatalf("caller received %q, want %q", out.String(), "response")
	}
}

func TestHandlerRouterRejects(t *testing.T) {
	id := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))

	cnode, err := core.NewNode(id, nil)
	if err != nil {
		t.Fatal(err)
	}

	n := NewNode()
	n.AddQueryHandler("player.", &testHandler{
		serve: func(iq *InboundQuery) { iq.Reject() },
	})

	router := &handlerRouter{node: n, cnode: cnode}

	q := astral.Launch(&astral.Query{
		Caller:      id,
		Target:      id,
		QueryString: "player.play",
	})
	_, err = router.RouteQuery(astral.NewContext(nil), q, nopWriteCloser{})
	if err == nil {
		t.Fatal("rejected query must return an error")
	}

	// unregistered op falls through with route-not-found
	q = astral.Launch(&astral.Query{
		Caller:      id,
		Target:      id,
		QueryString: "other.op",
	})
	_, err = router.RouteQuery(astral.NewContext(nil), q, nopWriteCloser{})
	if err == nil {
		t.Fatal("unregistered op must return an error")
	}
}

type testHandler struct {
	mu    sync.Mutex
	serve func(*InboundQuery)
}

func (h *testHandler) HandleQuery(q *InboundQuery) {
	h.mu.Lock()
	serve := h.serve
	h.mu.Unlock()
	if serve != nil {
		serve(q)
	} else {
		q.Reject()
	}
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }

// closeSignalWriter records the handler's writes and closes closed when the
// handler closes its end.
//
// why: the handler writes from its own goroutine. Closing the channel orders
// every write before the test's receive, so the buffer is read only after the
// last write.
type closeSignalWriter struct {
	bytes.Buffer
	closed chan struct{}
}

func (w *closeSignalWriter) Close() error {
	close(w.closed)
	return nil
}

func TestHandlerRouterRouteQueryTargetMismatch(t *testing.T) {
	id := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))
	other := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))
	cnode, err := core.NewNode(id, nil)
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	n := NewNode()
	n.AddQueryHandler("player.", &testHandler{
		serve: func(iq *InboundQuery) {
			calls.Add(1)
			iq.Reject()
		},
	})
	router := &handlerRouter{node: n, cnode: cnode}

	q := astral.Launch(&astral.Query{Caller: id, Target: other, QueryString: "player.play"})
	w, err := router.RouteQuery(astral.NewContext(nil), q, nopWriteCloser{})
	if w != nil || !errors.Is(err, &astral.ErrRouteNotFound{}) {
		t.Fatalf("RouteQuery() = (%v, %v), want (nil, route not found)", w, err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("handler called %d times for another target, want 0", got)
	}
}

// note: the handler blocks until the test releases it, so only the context can end RouteQuery.
func TestHandlerRouterRouteQueryCanceled(t *testing.T) {
	id := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))
	cnode, err := core.NewNode(id, nil)
	if err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	accepted := make(chan bool, 1)
	n := NewNode()
	n.AddQueryHandler("player.", &testHandler{
		serve: func(iq *InboundQuery) {
			<-release
			accepted <- iq.Accept() != nil
		},
	})
	router := &handlerRouter{node: n, cnode: cnode}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	q := astral.Launch(&astral.Query{Caller: id, Target: id, QueryString: "player.play"})
	w, err := router.RouteQuery(ctx, q, nopWriteCloser{})
	close(release)

	var rejected *astral.ErrRejected
	if w != nil || !errors.As(err, &rejected) || rejected.Code != astral.CodeCanceled {
		t.Fatalf("RouteQuery() = (%v, %v), want (nil, rejected with CodeCanceled)", w, err)
	}

	select {
	case ok := <-accepted:
		if ok {
			t.Fatal("handler accepted a query that RouteQuery already rejected")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after release")
	}
}

func TestHandlerRouterString(t *testing.T) {
	if got := (&handlerRouter{}).String(); got != "mobile.wrapper" {
		t.Fatalf("String() = %q, want %q", got, "mobile.wrapper")
	}
}
