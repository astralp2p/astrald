package ether

import (
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/net/ipv4"
)

// holdUDPPort binds a udp4 socket on a free port until the test ends and returns the port.
func holdUDPPort(t *testing.T) int {
	t.Helper()

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	return conn.LocalAddr().(*net.UDPAddr).Port
}

// TestSetupSocketFailsOnABusyPort pins that setupSocket returns the bind error and leaves the socket nil.
func TestSetupSocketFailsOnABusyPort(t *testing.T) {
	mod := &Module{config: Config{UDPPort: holdUDPPort(t)}}

	if err := mod.setupSocket(); err == nil {
		mod.socket.Close()
		t.Fatal("setupSocket() = nil; want a bind error")
	}
	if mod.socket != nil {
		t.Error("socket is set after a failed setup")
	}
}

// TestConfigureSocketFailsOnAClosedConn pins that configureSocket reports a failed TTL set as "set ttl".
func TestConfigureSocketFailsOnAClosedConn(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	conn.Close()

	err = configureSocket(ipv4.NewPacketConn(conn))
	if err == nil {
		t.Fatal("configureSocket() = nil; want an error")
	}
	if !strings.Contains(err.Error(), "set ttl") {
		t.Errorf("configureSocket() = %q; want it to name \"set ttl\"", err)
	}
	if errors.Unwrap(err) == nil {
		t.Errorf("configureSocket() = %q; want it to wrap the cause", err)
	}
}
