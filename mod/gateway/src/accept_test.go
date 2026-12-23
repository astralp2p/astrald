package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
)

// A socket connection that closes before presenting a nonce is rejected with an
// error; the gateway does not dereference the missing nonce.
func TestHandleInboundRejectsConnClosedBeforeNonce(t *testing.T) {
	tests := []struct {
		name string
		sent []byte // written by the client before it closes
	}{
		{name: "close only"},
		{name: "newline then close", sent: []byte("\n")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			gw := &Module{
				log: log.New(astral.GenerateIdentity()),
				ctx: astral.NewContext(ctx),
			}

			clientEnd, gatewayEnd := net.Pipe()
			defer gatewayEnd.Close()
			// why: a gateway that waits for more input fails the test instead of hanging it.
			gatewayEnd.SetReadDeadline(time.Now().Add(2 * time.Second))

			go func() {
				if len(tt.sent) > 0 {
					clientEnd.Write(tt.sent)
				}
				clientEnd.Close()
			}()

			stop, err := gw.handleInbound(ctx, pipeConn{Conn: gatewayEnd})
			if err == nil {
				t.Fatal("handleInbound accepted a connection that sent no nonce")
			}
			if stop {
				t.Fatal("handleInbound stopped the listener")
			}
		})
	}
}

// note: acceptConnector returns a gateway module holding one connector for a
// fresh target, and that connector.
func acceptConnector(t *testing.T, reserved *idleConn) (*Module, *connector) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	gw := &Module{log: log.New(astral.GenerateIdentity()), ctx: astral.NewContext(ctx)}
	c := &connector{
		Identity: astral.GenerateIdentity(),
		Nonce:    astral.NewNonce(),
		Target:   astral.GenerateIdentity(),
		reserved: reserved,
	}
	gw.connectors.Add(c)
	return gw, c
}

// note: acceptPresentNonce runs handleInbound on a pipe whose client end
// presents nonce, and returns the client end with the handler's results.
func acceptPresentNonce(t *testing.T, gw *Module, nonce astral.Nonce) (net.Conn, bool, error) {
	t.Helper()

	clientEnd, gatewayEnd := net.Pipe()
	t.Cleanup(func() { clientEnd.Close(); gatewayEnd.Close() })
	// why: a handler that waits for more input fails the test instead of hanging it.
	clientEnd.SetDeadline(time.Now().Add(10 * time.Second))
	gatewayEnd.SetDeadline(time.Now().Add(10 * time.Second))

	sent := make(chan error, 1)
	go func() { sent <- channel.New(clientEnd).Send(&nonce) }()

	stop, err := gw.handleInbound(context.Background(), pipeConn{Conn: gatewayEnd})
	if sendErr := <-sent; sendErr != nil {
		t.Fatalf("client nonce send: %v", sendErr)
	}
	return clientEnd, stop, err
}

// note: acceptAssertClosed fails the test unless the gateway closed its end of the client's pipe.
func acceptAssertClosed(t *testing.T, clientEnd net.Conn) {
	t.Helper()

	if _, err := clientEnd.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("client read returned %v; want %v from a conn the gateway closed", err, io.EOF)
	}
}

// note: a connector whose reserved conn is already taken refuses the inbound
// conn with an error, closes it, and is removed.
func TestHandleInboundRejectsConnectorWithoutReservedConn(t *testing.T) {
	gw, c := acceptConnector(t, nil)

	clientEnd, stop, err := acceptPresentNonce(t, gw, c.Nonce)

	if want := "no reserved conn for " + c.Target.String(); err == nil || err.Error() != want {
		t.Fatalf("handleInbound returned %v; want %q", err, want)
	}
	if stop {
		t.Fatal("handleInbound stopped the listener")
	}
	if n := len(gw.connectors.Clone()); n != 0 {
		t.Fatalf("gateway holds %v connectors; want the used one removed", n)
	}
	acceptAssertClosed(t, clientEnd)
}

// note: a connector whose reserved conn closed before activation drops the
// inbound conn without an error and is removed.
func TestHandleInboundClosesConnWhenActivationFails(t *testing.T) {
	local, remote := net.Pipe()
	t.Cleanup(func() { local.Close(); remote.Close() })
	target := astral.GenerateIdentity()
	reserved := newIdleConn(pipeConn{Conn: local}, roleGateway, target, log.New(target))
	reserved.Close()
	gw, c := acceptConnector(t, reserved)

	clientEnd, stop, err := acceptPresentNonce(t, gw, c.Nonce)

	if err != nil || stop {
		t.Fatalf("handleInbound returned (%v, %v); want (false, nil)", stop, err)
	}
	if n := len(gw.connectors.Clone()); n != 0 {
		t.Fatalf("gateway holds %v connectors; want the used one removed", n)
	}
	if c.takeIdleConn() != nil {
		t.Fatal("the connector still holds its reserved conn")
	}
	acceptAssertClosed(t, clientEnd)
}
