package tc

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"
)

// note: controlConnectTimeout bounds every wait on the fake TCP control port and on net.Pipe.
const controlConnectTimeout = 5 * time.Second

// note: controlConnectSession holds what the fake TCP control port saw on its one connection.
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

// note: the closed port is an ephemeral port released just before the dial.
func controlConnectClosedAddr(t *testing.T) string {
	t.Helper()
	ln := controlConnectListen(t)
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// note: controlConnectServe answers each line with fakeReply and reports the read error that ends the session.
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

	if ctl.ControlAddr != ln.Addr().String() {
		t.Errorf("Control.ControlAddr = %q; want %q", ctl.ControlAddr, ln.Addr().String())
	}
	if ctl.WaitClose() == nil {
		t.Fatal("WaitClose returned a nil channel")
	}
	select {
	case <-ctl.WaitClose():
		t.Error("WaitClose is closed on a fresh connection")
	default:
	}

	ln.(*net.TCPListener).SetDeadline(time.Now().Add(controlConnectTimeout))
	server, err := ln.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	server.Close()

	waitErr := make(chan error, 1)
	go func() { waitErr <- ctl.Wait() }()
	select {
	case err = <-waitErr:
	case <-time.After(controlConnectTimeout):
		t.Fatal("Wait did not return after the control port closed")
	}
	if !errors.Is(err, io.EOF) {
		t.Errorf("Wait error = %v; want io.EOF", err)
	}
	select {
	case <-ctl.WaitClose():
	default:
		t.Error("WaitClose is still open after the control port closed")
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
	var te *textproto.Error
	if !errors.As(err, &te) || te.Code != 552 || te.Msg != "Unrecognized key" {
		t.Errorf("GetConf on a 552 reply error = %v; want textproto.Error 552 %q", err, "Unrecognized key")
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
	// why: a Close that leaves the pipe open must fail the test, not block GetInfo's write forever.
	client.SetDeadline(time.Now().Add(controlConnectTimeout))
	ctl := New(client)

	if err := ctl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	v, err := ctl.GetInfo("version")
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("GetInfo after Close = (%q, %v); want io.ErrClosedPipe", v, err)
	}
}
