package fwd

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// note: awaitClosed fails the test when ch stays open past moduleTestDeadline.
func awaitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(moduleTestDeadline):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// note: listenLoopback returns a loopback TCP listener closed at test end.
func listenLoopback(t *testing.T) net.Listener {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// note: tcpRun is one running TCPServer; err is valid after done is closed.
type tcpRun struct {
	srv    *TCPServer
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// note: startTCPServer binds a TCPServer on a loopback port and runs it until test end.
func startTCPServer(t *testing.T, router astral.Router) *tcpRun {
	t.Helper()

	srv, err := NewTCPServer(&Module{}, "127.0.0.1:0", router)
	if err != nil {
		t.Fatalf("NewTCPServer: %v", err)
	}

	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	run := &tcpRun{srv: srv, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(run.done)
		run.err = srv.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		awaitClosed(t, run.done, "Run to return after cancel")
	})
	return run
}

func TestNewTCPTargetRejectsMalformedAddress(t *testing.T) {
	target, err := NewTCPTarget("not-a-host:port:x", astral.GenerateIdentity())
	if err == nil {
		t.Errorf("NewTCPTarget returned nil error for a malformed address")
	}
	if target != nil {
		t.Errorf("target = %v, want nil", target)
	}
}

func TestTCPTargetResolvesAddressAndFormatsString(t *testing.T) {
	target, err := NewTCPTarget("127.0.0.1:9000", astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTCPTarget: %v", err)
	}

	if got := target.addr.String(); got != "127.0.0.1:9000" {
		t.Errorf("addr = %q, want %q", got, "127.0.0.1:9000")
	}
	if got := target.String(); got != "tcp://127.0.0.1:9000" {
		t.Errorf("String() = %q, want %q", got, "tcp://127.0.0.1:9000")
	}
}

func TestTCPTargetRouteQueryRejectsUnavailableWhenNothingListens(t *testing.T) {
	l := listenLoopback(t)
	addr := l.Addr().String()
	l.Close()

	target, err := NewTCPTarget(addr, astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTCPTarget: %v", err)
	}

	w := newRecordingWriteCloser()
	ctx := astral.NewContext(context.Background())
	got, err := target.RouteQuery(ctx, astral.Launch(astral.NewQuery(nil, nil, "")), w)

	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeUnavailable {
		t.Errorf("err = %v, want *astral.ErrRejected{Code: CodeUnavailable}", err)
	}
	if got != nil {
		t.Errorf("writer = %v, want nil", got)
	}
}

func TestTCPTargetRouteQueryBridgesBothDirections(t *testing.T) {
	l := listenLoopback(t)

	received := make(chan string, 1)
	go func() {
		peer, err := l.Accept()
		if err != nil {
			received <- "accept error: " + err.Error()
			return
		}
		defer peer.Close()

		buf := make([]byte, 4)
		if _, err := io.ReadFull(peer, buf); err != nil {
			received <- "read error: " + err.Error()
			return
		}
		received <- string(buf)
		peer.Write([]byte("hello"))
	}()

	target, err := NewTCPTarget(l.Addr().String(), astral.GenerateIdentity())
	if err != nil {
		t.Fatalf("NewTCPTarget: %v", err)
	}

	w := newRecordingWriteCloser()
	ctx := astral.NewContext(context.Background())
	out, err := target.RouteQuery(ctx, astral.Launch(astral.NewQuery(nil, nil, "")), w)
	if err != nil {
		t.Fatalf("RouteQuery: %v", err)
	}
	t.Cleanup(func() { out.Close() })

	if _, err := out.Write([]byte("ping")); err != nil {
		t.Fatalf("write to returned conn: %v", err)
	}
	select {
	case got := <-received:
		if got != "ping" {
			t.Errorf("peer received %q, want %q", got, "ping")
		}
	case <-time.After(moduleTestDeadline):
		t.Fatalf("timed out waiting for the peer to receive the bytes")
	}

	awaitClosed(t, w.Done(), "the writer to be closed after the peer closed")
	if got := string(w.written()); got != "hello" {
		t.Errorf("writer received %q, want %q", got, "hello")
	}
}

func TestNewTCPServerFailsOnHeldAddress(t *testing.T) {
	l := listenLoopback(t)

	srv, err := NewTCPServer(&Module{}, l.Addr().String(), newRecordingRouter(nil, nil))
	if err == nil {
		srv.listener.Close()
		t.Errorf("NewTCPServer on a held address returned nil error")
	}
	if srv != nil {
		t.Errorf("server = %v, want nil", srv)
	}
}

func TestTCPServerRunReturnsNilWhenContextCancelled(t *testing.T) {
	run := startTCPServer(t, newRecordingRouter(nil, nil))

	run.cancel()

	awaitClosed(t, run.done, "Run to return after cancel")
	if run.err != nil {
		t.Errorf("Run = %v, want nil", run.err)
	}
}

func TestTCPServerRunClosesClientWhenRouterFails(t *testing.T) {
	router := newRecordingRouter(nil, errors.New("route failed"))
	run := startTCPServer(t, router)

	client, err := net.Dial("tcp", run.srv.listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { client.Close() })

	// why: the deadline only bounds a failing run; a passing run ends on EOF.
	client.SetReadDeadline(time.Now().Add(moduleTestDeadline))
	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("client read err = %v, want io.EOF", err)
	}
}

func TestTCPServerRunForwardsClientBytesAndClosesTarget(t *testing.T) {
	dst := newRecordingWriteCloser()
	router := newRecordingRouter(dst, nil)
	run := startTCPServer(t, router)

	client, err := net.Dial("tcp", run.srv.listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { client.Close() })

	if _, err := client.Write([]byte("abc")); err != nil {
		t.Fatalf("client write: %v", err)
	}
	client.Close()

	awaitClosed(t, dst.Done(), "the target writer to be closed after the client closed")
	if got := string(dst.written()); got != "abc" {
		t.Errorf("target received %q, want %q", got, "abc")
	}

	calls := router.recorded()
	if len(calls) != 1 {
		t.Fatalf("router calls = %d, want 1", len(calls))
	}
	if q := calls[0].query.Query; q.QueryString != "" {
		t.Errorf("query string = %q, want empty", q.QueryString)
	}
}

func TestTCPServerStringAndTarget(t *testing.T) {
	router := newRecordingRouter(nil, nil)
	srv, err := NewTCPServer(&Module{}, "127.0.0.1:0", router)
	if err != nil {
		t.Fatalf("NewTCPServer: %v", err)
	}
	t.Cleanup(func() { srv.listener.Close() })

	if got := srv.String(); got != "tcp://127.0.0.1:0" {
		t.Errorf("String() = %q, want %q", got, "tcp://127.0.0.1:0")
	}
	if srv.Target() != astral.Router(router) {
		t.Errorf("Target() = %v, want the constructor's router", srv.Target())
	}
}
