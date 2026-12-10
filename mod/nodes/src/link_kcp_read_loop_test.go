package nodes

import (
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	kcpsrc "github.com/astralp2p/astrald/mod/kcp/src"
	"github.com/astralp2p/astrald/mod/nodes/frames"
	kcpgo "github.com/xtaci/kcp-go/v5"
)

// kcpPair returns both ends of a kcp session over loopback, each past its first read, with no bytes in flight.
func kcpPair(t *testing.T) (out, in *kcpsrc.WrappedConn) {
	t.Helper()
	listener, err := kcpgo.ListenWithOptions("127.0.0.1:0", nil, 0, 0)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind dialer: %v", err)
	}
	t.Cleanup(func() { udp.Close() })
	sess, err := kcpgo.NewConn(listener.Addr().String(), nil, 0, 0, udp)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	out = kcpsrc.WrapKCPConn(sess, nil, nil, true, effectTimeout)

	// why: the listener accepts a session at its first segment.
	if _, err := out.Write([]byte("hello")); err != nil {
		t.Fatalf("dialer write: %v", err)
	}
	listener.SetDeadline(time.Now().Add(effectTimeout))
	accepted, err := listener.AcceptKCP()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	in = kcpsrc.WrapKCPConn(accepted, nil, nil, false, effectTimeout)
	readExactly(t, in, "hello", effectTimeout)
	// why: a conn's first read clears its dial deadline, which the handshake does
	// before a link exists; a clear racing the link's writes is a kcp-go data race.
	if _, err := in.Write([]byte("hi")); err != nil {
		t.Fatalf("accepting end write: %v", err)
	}
	readExactly(t, out, "hi", effectTimeout)
	return out, in
}

// TestKCPLinkReadLoopsNeverWaitOnWrites: both ends of a kcp link write frames
// as fast as the link takes them, and each end's read loop answers every frame
// with a frame of its own, a Reset for a session it does not hold. Every write
// completes and both links stay up.
//
// why kcp: its send window, 32 segments, stays full while the peer reads
// nothing; a read loop that waits for a write then stops reading for its peer,
// and two such ends wait on each other until the write watchdog closes both
// (e2e swarm-apps-talk, kcp phase).
func TestKCPLinkReadLoopsNeverWaitOnWrites(t *testing.T) {
	const count, stall = 300, 2 * time.Second
	out, in := kcpPair(t)
	k := exonetmod.LinkKeepalive{Idle: time.Minute, Timeout: stall}
	mod := &Module{log: log.New(astral.Anyone)}
	a := newLink(mod, keepaliveConn{pipeIdentityConn{out}, k}, astral.NewNonce(), true)
	b := newLink(mod, keepaliveConn{pipeIdentityConn{in}, k}, astral.NewNonce(), false)
	t.Cleanup(func() { a.Close(); b.Close() })

	payload := make([]byte, 1024)
	errs := make(chan error, 2)
	for _, l := range []*Link{a, b} {
		go func() {
			for i := 0; i < count; i++ {
				if err := l.Send(&frames.Data{Nonce: astral.NewNonce(), Payload: payload}); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}()
	}
	for range 2 {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("a write failed: %v (link errors %v, %v)", err, a.Err(), b.Err())
			}
		case <-time.After(effectTimeout + stall):
			t.Fatalf("the writes did not complete (link errors %v, %v)", a.Err(), b.Err())
		}
	}
	if a.Err() != nil || b.Err() != nil {
		t.Fatalf("links closed with %v and %v; want both up", a.Err(), b.Err())
	}
}
