package tcp

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// serverRunLog records every entry a module logger emits and signals when the
// server logs that it bound its listener.
type serverRunLog struct {
	mu      sync.Mutex
	lines   []string
	seen    atomic.Bool
	started chan struct{}
}

func newServerRunLog() *serverRunLog {
	return &serverRunLog{started: make(chan struct{})}
}

// note: the logger calls LogEntry under its root mutex, so LogEntry must not block.
func (l *serverRunLog) LogEntry(e *log.Entry) {
	var parts []string
	for _, o := range e.Objects {
		parts = append(parts, astral.Stringify(o))
	}
	line := strings.Join(parts, "")

	l.mu.Lock()
	l.lines = append(l.lines, line)
	l.mu.Unlock()

	if strings.Contains(line, "started server") && l.seen.CompareAndSwap(false, true) {
		close(l.started)
	}
}

func (l *serverRunLog) contains(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		if strings.Contains(line, s) {
			return true
		}
	}
	return false
}

// serverRunModule returns a bare module whose logger feeds a serverRunLog.
func serverRunModule() (*Module, *serverRunLog) {
	sink := newServerRunLog()
	mod := &Module{log: log.New(astral.GenerateIdentity())}
	mod.log.AddLogger(sink)
	return mod, sink
}

// serverRunHoldPort binds a port on every interface and returns it. The port
// stays bound until the test ends.
func serverRunHoldPort(t *testing.T) astral.Uint16 {
	t.Helper()

	hold, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatalf("hold port: %v", err)
	}
	t.Cleanup(func() { hold.Close() })

	return astral.Uint16(hold.Addr().(*net.TCPAddr).Port)
}

// serverRunStart runs a server on an OS-chosen port and returns the address it
// bound and the channel that receives Run's result.
//
// why: port 0 makes the bind itself pick a free port, so no other process can
// take the port between a reservation and the bind. The started log line marks
// the moment the listener is set, so no dial is retried.
func serverRunStart(t *testing.T, handler exonetmod.EphemeralHandler) (*Server, string, <-chan error) {
	t.Helper()

	mod, sink := serverRunModule()
	srv := NewServer(mod, 0, handler)
	t.Cleanup(func() { srv.Close() })
	result := startRun(t, srv)

	select {
	case <-sink.started:
	case err := <-result:
		t.Fatalf("Run returned %v before it bound a listener", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server never logged that it started")
	}

	srv.mu.Lock()
	port := srv.listener.Addr().(*net.TCPAddr).Port
	srv.mu.Unlock()

	return srv, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), result
}

// TestServerRunFailsWhenPortIsBound pins that Run returns a listen error
// instead of blocking when another listener holds its port.
func TestServerRunFailsWhenPortIsBound(t *testing.T) {
	port := serverRunHoldPort(t)
	mod, _ := serverRunModule()
	handler := func(context.Context, exonetmod.Conn) (bool, error) { return false, nil }
	srv := NewServer(mod, port, handler)
	t.Cleanup(func() { srv.Close() })

	select {
	case err := <-startRun(t, srv):
		if err == nil || !strings.Contains(err.Error(), "failed to listen") {
			t.Fatalf("Run returned %v; want an error containing %q", err, "failed to listen")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return on a bound port")
	}
}

// TestServerRunStopsWhenHandlerAsksToStop pins that a handler returning
// stopListener=true closes Done and makes Run return nil.
func TestServerRunStopsWhenHandlerAsksToStop(t *testing.T) {
	handler := func(context.Context, exonetmod.Conn) (bool, error) { return true, nil }
	srv, addr, result := serverRunStart(t, handler)

	client, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	select {
	case <-srv.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed after the handler asked to stop")
	}

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Run returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the handler asked to stop")
	}
}

// TestServerRunClosesConnOnHandlerError pins that a handler error closes the
// accepted conn, so the client reads EOF, and leaves the server running.
func TestServerRunClosesConnOnHandlerError(t *testing.T) {
	handler := func(context.Context, exonetmod.Conn) (bool, error) {
		return false, errors.New("handler refused")
	}
	srv, addr, _ := serverRunStart(t, handler)

	client, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	if _, err := client.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("client read returned %v; want io.EOF", err)
	}

	select {
	case <-srv.Done():
		t.Fatal("a handler error closed the server")
	default:
	}
}

// TestServerCloseTwiceReturnsNil pins that a repeated Close is a no-op that
// returns nil and leaves Done closed.
func TestServerCloseTwiceReturnsNil(t *testing.T) {
	mod, _ := serverRunModule()
	handler := func(context.Context, exonetmod.Conn) (bool, error) { return false, nil }
	srv := NewServer(mod, 0, handler)

	if err := srv.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("second close returned %v, want nil", err)
	}

	select {
	case <-srv.Done():
	default:
		t.Fatal("Done not closed after two Close calls")
	}
}

// TestStartServerReturnsWhenPortIsHeld pins that startServer logs the listen
// error and returns instead of blocking when its configured port is taken.
func TestStartServerReturnsWhenPortIsHeld(t *testing.T) {
	port := serverRunHoldPort(t)
	mod, sink := serverRunModule()
	mod.config.ListenPort = int(port)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	done := make(chan struct{})
	go func() {
		defer close(done)
		mod.startServer(ctx)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("startServer did not return on a held port")
	}

	if !sink.contains("failed to listen") {
		t.Fatal("startServer did not log the listen error")
	}
}
