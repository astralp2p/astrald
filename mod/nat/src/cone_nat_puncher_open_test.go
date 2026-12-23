package nat

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func openedConePuncher(t *testing.T) *conePuncher {
	t.Helper()
	p, err := newConePuncher(nil, nil)
	if err != nil {
		t.Fatalf("newConePuncher: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestConePuncherOpenIsIdempotent(t *testing.T) {
	p := openedConePuncher(t)

	first, err := p.Open()
	if err != nil {
		t.Fatalf("Open() = %v; want nil", err)
	}
	if first == 0 {
		t.Fatal("Open() bound port 0")
	}
	conn := p.conn

	second, err := p.Open()
	if err != nil {
		t.Fatalf("second Open() = %v; want nil", err)
	}
	if second != first {
		t.Errorf("second Open() = port %d; want the same port %d", second, first)
	}
	if p.conn != conn {
		t.Error("second Open() replaced the socket")
	}
}

func TestConePuncherOpenAfterCloseBindsNewSocket(t *testing.T) {
	p := openedConePuncher(t)

	if _, err := p.Open(); err != nil {
		t.Fatalf("Open() = %v; want nil", err)
	}
	old := p.conn
	if err := p.Close(); err != nil {
		t.Fatalf("Close() = %v; want nil", err)
	}
	if p.conn != nil {
		t.Fatal("Close() kept the socket")
	}

	port, err := p.Open()
	if err != nil {
		t.Fatalf("Open() after Close = %v; want nil", err)
	}
	if port == 0 {
		t.Error("Open() after Close bound port 0")
	}
	if p.conn == nil || p.conn == old {
		t.Error("Open() after Close did not bind a new socket")
	}
	if _, ok := p.conn.LocalAddr().(*net.UDPAddr); !ok {
		t.Errorf("socket address is %T; want *net.UDPAddr", p.conn.LocalAddr())
	}
}

func TestConePuncherOpenRequiresSession(t *testing.T) {
	_, err := (&conePuncher{}).Open()

	if err == nil || !strings.Contains(err.Error(), "session is required") {
		t.Fatalf("Open() error = %v; want \"session is required\"", err)
	}
}

func TestConePuncherSendFromSocketRequiresOpenSocket(t *testing.T) {
	p := openedConePuncher(t)

	err := p.sendFromSocket([]byte("x"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}, 3)
	if err == nil || !strings.Contains(err.Error(), "no UDP connection available") {
		t.Fatalf("sendFromSocket() error = %v; want \"no UDP connection available\"", err)
	}
}

// failingWriteConn is a scriptedConn whose WriteTo fails and counts its calls.
type failingWriteConn struct {
	scriptedConn
	err      error
	attempts int
}

func (c *failingWriteConn) WriteTo([]byte, net.Addr) (int, error) {
	c.attempts++
	return 0, c.err
}

func TestConePuncherSendFromSocketStopsAtFirstWriteError(t *testing.T) {
	errWrite := errors.New("write failed")
	conn := &failingWriteConn{err: errWrite}
	p := openedConePuncher(t)
	p.conn = conn

	err := p.sendFromSocket([]byte("x"), udpAddr(t, "203.0.113.9:6000"), 3)
	if !errors.Is(err, errWrite) {
		t.Fatalf("sendFromSocket() error = %v; want %v", err, errWrite)
	}
	if conn.attempts != 1 {
		t.Errorf("WriteTo attempted %d times; want 1", conn.attempts)
	}
}
