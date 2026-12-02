package tc

import (
	"bufio"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// controlConnectTimeout bounds every wait on the fake TCP control port.
const controlConnectTimeout = 5 * time.Second

// controlConnectSession is what the fake TCP control port saw on its one connection.
type controlConnectSession struct {
	lines   []string
	readErr error
}

func controlConnectListen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

// controlConnectClosedAddr returns a 127.0.0.1 address with no listener.
func controlConnectClosedAddr(t *testing.T) string {
	t.Helper()
	ln := controlConnectListen(t)
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// controlConnectServe serves one TCP control connection with fakeReply and reports the lines it
// received and the read error that ended the session.
func controlConnectServe(t *testing.T, methods, cookieFile string, cookie []byte) (string, <-chan controlConnectSession) {
	t.Helper()
	ln := controlConnectListen(t)
	done := make(chan controlConnectSession, 1)

	go func() {
		var s controlConnectSession
		defer func() { done <- s }()

		conn, err := ln.Accept()
		if err != nil {
			s.readErr = err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(controlConnectTimeout))

		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				s.readErr = err
				return
			}
			line = strings.TrimRight(line, "\r\n")
			s.lines = append(s.lines, line)

			if _, err = conn.Write([]byte(fakeReply(line, methods, cookieFile, cookie))); err != nil {
				s.readErr = err
				return
			}
		}
	}()

	return ln.Addr().String(), done
}

func controlConnectAwait(t *testing.T, done <-chan controlConnectSession) controlConnectSession {
	t.Helper()
	select {
	case s := <-done:
		return s
	case <-time.After(controlConnectTimeout):
		t.Fatal("the fake control port did not finish its session")
		return controlConnectSession{}
	}
}

func TestConnectClosedPort(t *testing.T) {
	ctl, err := Connect(Config{ControlAddr: controlConnectClosedAddr(t)})
	if err == nil {
		ctl.Close()
		t.Fatal("Connect to a closed port returned nil error")
	}
	if ctl != nil {
		t.Errorf("Connect to a closed port returned Control %p; want nil", ctl)
	}
}

func TestConnectOpenPort(t *testing.T) {
	ln := controlConnectListen(t)

	ctl, err := Connect(Config{ControlAddr: ln.Addr().String()})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if ctl == nil {
		t.Fatal("Connect returned a nil Control with nil error")
	}
	defer ctl.Close()

	select {
	case <-ctl.WaitClose():
		t.Error("WaitClose is closed on a fresh connection")
	default:
	}
}

func TestOpenClosedPort(t *testing.T) {
	ctl, err := Open(Config{ControlAddr: controlConnectClosedAddr(t)})
	if err == nil {
		ctl.Close()
		t.Fatal("Open on a closed port returned nil error")
	}
	if ctl != nil {
		t.Errorf("Open on a closed port returned Control %p; want nil", ctl)
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "dial" {
		t.Errorf("Open error = %v; want the dial error", err)
	}
}

// note: over TCP a NULL-only daemon is refused, and Open closes the connection it dialed.
func TestOpenRefusesNullOverTCP(t *testing.T) {
	addr, done := controlConnectServe(t, "NULL", "", nil)

	ctl, err := Open(Config{ControlAddr: addr})
	if err == nil {
		ctl.Close()
		t.Fatal("Open accepted a control port that asks for no authentication")
	}
	if want := "no supported auth method"; err.Error() != want {
		t.Errorf("Open error = %q; want %q", err, want)
	}
	if ctl != nil {
		t.Errorf("Open returned Control %p with an error; want nil", ctl)
	}

	s := controlConnectAwait(t, done)
	if !errors.Is(s.readErr, io.EOF) {
		t.Errorf("control port read error = %v; want io.EOF", s.readErr)
	}
	if want := []string{"PROTOCOLINFO 1"}; !slices.Equal(s.lines, want) {
		t.Errorf("control port received %q; want %q", s.lines, want)
	}
}

func TestOpenWithSafeCookie(t *testing.T) {
	path, cookie := writeSecret(t, cookieLen)
	addr, done := controlConnectServe(t, "SAFECOOKIE", path, cookie)

	ctl, err := Open(Config{ControlAddr: addr})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err = ctl.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}

	s := controlConnectAwait(t, done)
	assertNotSent(t, s.lines, cookie)
	if !slices.ContainsFunc(s.lines, func(l string) bool { return strings.HasPrefix(l, "AUTHENTICATE ") }) {
		t.Errorf("no AUTHENTICATE line; control port received %q", s.lines)
	}
}

func TestGetConfNoValue(t *testing.T) {
	v, err := New(newScriptedConn("250 OK\r\n")).GetConf("SocksPort")
	if err == nil || err.Error() != "no value set" {
		t.Errorf("GetConf on 250 OK = (%q, %v); want error %q", v, err, "no value set")
	}
	if v != "" {
		t.Errorf("GetConf on 250 OK value = %q; want empty", v)
	}
}

func TestGetConfErrorReply(t *testing.T) {
	v, err := New(newScriptedConn("552 Unrecognized key\r\n")).GetConf("Bogus")
	if err == nil {
		t.Fatalf("GetConf on a 552 reply = (%q, nil); want an error", v)
	}
	if v != "" {
		t.Errorf("GetConf on a 552 reply value = %q; want empty", v)
	}
}

func TestGetInfoNoValue(t *testing.T) {
	v, err := New(newScriptedConn("250 OK\r\n")).GetInfo("version")
	if err == nil || err.Error() != "no value set" {
		t.Errorf("GetInfo on 250 OK = (%q, %v); want error %q", v, err, "no value set")
	}
	if v != "" {
		t.Errorf("GetInfo on 250 OK value = %q; want empty", v)
	}
}

func TestCloseFailsLaterRequests(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	ctl := New(client)

	if err := ctl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if v, err := ctl.GetInfo("version"); err == nil {
		t.Errorf("GetInfo after Close = (%q, nil); want an error", v)
	}
}
