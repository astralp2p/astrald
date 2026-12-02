package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/gateway"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
)

// note: idleConnWaitTimeout bounds every wait in these tests, so a stuck event loop
// fails the test instead of hanging the suite.
const idleConnWaitTimeout = 10 * time.Second

// note: idleConnPair returns an idle conn of the given role over one end of an
// in-memory pipe, and the peer end of that pipe.
func idleConnPair(t *testing.T, role connRole) (*idleConn, net.Conn) {
	t.Helper()

	local, peer := net.Pipe()
	t.Cleanup(func() { local.Close(); peer.Close() })
	// why: a peer read or write the event loop never answers fails instead of blocking.
	peer.SetDeadline(time.Now().Add(idleConnWaitTimeout))

	id := astral.GenerateIdentity()
	return newIdleConn(pipeConn{Conn: local}, role, id, log.New(id)), peer
}

// note: idleConnRun starts the event loop and returns a channel closed when it returns.
func idleConnRun(conn *idleConn) <-chan struct{} {
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		conn.eventLoop(context.Background())
	}()
	return exited
}

// note: idleConnWait fails the test unless ch closes within idleConnWaitTimeout.
func idleConnWait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(idleConnWaitTimeout):
		t.Fatalf("%s never happened", what)
	}
}

// note: idleConnClosed reports whether ch is already closed.
func idleConnClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// note: idleConnReceive reads one object from the peer end.
func idleConnReceive(t *testing.T, peer net.Conn) astral.Object {
	t.Helper()

	obj, err := channel.New(peer).Receive()
	if err != nil {
		t.Fatalf("peer receive: %v", err)
	}
	return obj
}

// note: idleConnSend writes one object from the peer end.
func idleConnSend(t *testing.T, peer net.Conn, obj astral.Object) {
	t.Helper()

	if err := channel.New(peer).Send(obj); err != nil {
		t.Fatalf("peer send %v: %v", obj.ObjectType(), err)
	}
}

// note: a client conn is never activated: only the gateway end hands a conn off.
func TestIdleConnActivateRefusesClientRole(t *testing.T) {
	conn, _ := idleConnPair(t, roleClient)

	err := conn.activate(context.Background())
	if err == nil || err.Error() != "activate called on non-gateway conn" {
		t.Fatalf("activate on a client conn returned %v; want \"activate called on non-gateway conn\"", err)
	}
}

// note: a gateway conn closed before activation reports ErrConnClosed.
func TestIdleConnActivateReturnsErrConnClosed(t *testing.T) {
	conn, _ := idleConnPair(t, roleGateway)
	conn.Close()

	if err := conn.activate(context.Background()); !errors.Is(err, ErrConnClosed) {
		t.Fatalf("activate on a closed conn returned %v; want %v", err, ErrConnClosed)
	}
}

// note: a gateway conn with no peer to acknowledge the handoff returns the context
// error once the caller gives up.
func TestIdleConnActivateReturnsContextError(t *testing.T) {
	conn, _ := idleConnPair(t, roleGateway)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := conn.activate(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("activate with a cancelled context returned %v; want %v", err, context.Canceled)
	}
	if idleConnClosed(conn.Done()) {
		t.Fatal("activate closed the conn on a cancelled context")
	}
}

// note: a client conn answers a ping with a pong, and the first frame confirms it.
func TestIdleConnEventLoopAnswersPing(t *testing.T) {
	conn, peer := idleConnPair(t, roleClient)
	exited := idleConnRun(conn)

	idleConnSend(t, peer, &gateway.Ping{})
	obj := idleConnReceive(t, peer)
	if pong, ok := obj.(*gateway.Ping); !ok || !bool(pong.Pong) {
		t.Fatalf("event loop answered %v; want a pong", obj)
	}
	idleConnWait(t, conn.Confirmed(), "confirmation after the first frame")
	if idleConnClosed(conn.Done()) {
		t.Fatal("event loop closed the conn after answering a ping")
	}

	peer.Close()
	idleConnWait(t, exited, "event loop exit after the peer closed")
	idleConnWait(t, conn.Done(), "conn close after the peer closed")
}

// note: a frame outside the ping/handoff protocol ends the event loop and closes the conn.
func TestIdleConnEventLoopClosesOnUnexpectedObject(t *testing.T) {
	conn, peer := idleConnPair(t, roleClient)
	exited := idleConnRun(conn)

	idleConnSend(t, peer, &astral.Ack{})

	idleConnWait(t, exited, "event loop exit after an unexpected frame")
	idleConnWait(t, conn.Done(), "conn close after an unexpected frame")
	if idleConnClosed(conn.Ready()) {
		t.Fatal("conn became ready after an unexpected frame")
	}
}

// note: a client conn acknowledges the gateway's handoff, becomes ready, and stays
// open for the link that follows.
func TestIdleConnEventLoopAcksHandoff(t *testing.T) {
	conn, peer := idleConnPair(t, roleClient)
	exited := idleConnRun(conn)

	idleConnSend(t, peer, &gateway.Handoff{})
	if obj := idleConnReceive(t, peer); obj.ObjectType() != (&gateway.HandoffAck{}).ObjectType() {
		t.Fatalf("event loop answered %v; want a handoff ack", obj.ObjectType())
	}

	idleConnWait(t, conn.Ready(), "ready after the handoff")
	idleConnWait(t, exited, "event loop exit after the handoff")
	if idleConnClosed(conn.Done()) {
		t.Fatal("event loop closed the conn after a successful handoff")
	}
	idleConnAssertOpen(t, conn, peer)
}

// note: activating a gateway conn sends the handoff; the client's ack makes the conn
// ready, activate returns nil, and the conn stays open for the pipe.
func TestIdleConnEventLoopHandsOffOnActivate(t *testing.T) {
	conn, peer := idleConnPair(t, roleGateway)

	activated := make(chan error, 1)
	go func() { activated <- conn.activate(context.Background()) }()
	// why: the loop reads the handoff signal before its first receive, so the
	// handoff goes out at once instead of after one handoffPollInterval.
	idleConnWait(t, conn.handoffCh, "handoff signal from activate")
	exited := idleConnRun(conn)

	if obj := idleConnReceive(t, peer); obj.ObjectType() != (&gateway.Handoff{}).ObjectType() {
		t.Fatalf("gateway sent %v; want a handoff", obj.ObjectType())
	}
	idleConnSend(t, peer, &gateway.HandoffAck{})

	select {
	case err := <-activated:
		if err != nil {
			t.Fatalf("activate returned %v after the handoff ack; want nil", err)
		}
	case <-time.After(idleConnWaitTimeout):
		t.Fatal("activate never returned after the handoff ack")
	}
	idleConnWait(t, exited, "event loop exit after the handoff ack")
	if idleConnClosed(conn.Done()) {
		t.Fatal("event loop closed the conn after a successful handoff")
	}
	idleConnAssertOpen(t, conn, peer)
}

// note: idleConnAssertOpen fails the test unless bytes written on the idle conn reach the peer.
func idleConnAssertOpen(t *testing.T, conn *idleConn, peer net.Conn) {
	t.Helper()

	payload := []byte("link")
	written := make(chan error, 1)
	go func() {
		_, err := conn.Write(payload)
		written <- err
	}()

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(peer, got); err != nil || string(got) != string(payload) {
		t.Fatalf("peer read %q, %v after the handoff; want %q", got, err, payload)
	}
	if err := <-written; err != nil {
		t.Fatalf("write on the handed-off conn: %v", err)
	}
}

// note: idleConnUnwritable is a pipe end whose writes fail while its reads still work.
type idleConnUnwritable struct {
	pipeConn
}

func (idleConnUnwritable) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// note: a reply that fails to send ends the event loop and closes the conn while
// the peer stays open.
func TestIdleConnEventLoopClosesWhenAReplyFails(t *testing.T) {
	tests := []struct {
		name string
		role connRole
		sent astral.Object // note: written by the peer before the reply; nil sends nothing
	}{
		{name: "client pong", role: roleClient, sent: &gateway.Ping{}},
		{name: "client handoff ack", role: roleClient, sent: &gateway.Handoff{}},
		{name: "gateway handoff", role: roleGateway},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, peer := idleConnPair(t, tt.role)
			// why: with the peer open, a loop that ignores the failed send blocks on its
			// next read for pingTimeout, past idleConnWaitTimeout.
			conn.Conn = idleConnUnwritable{conn.Conn.(pipeConn)}
			if tt.role == roleGateway {
				conn.handoffOnce.Do(func() { close(conn.handoffCh) })
			}
			exited := idleConnRun(conn)

			if tt.sent != nil {
				// note: a pipe write returns only after the loop has read every byte.
				idleConnSend(t, peer, tt.sent)
			}

			idleConnWait(t, exited, "event loop exit after a failed reply")
			idleConnWait(t, conn.Done(), "conn close after a failed reply")
			if idleConnClosed(conn.Ready()) {
				t.Fatal("conn became ready although its reply failed")
			}
		})
	}
}
