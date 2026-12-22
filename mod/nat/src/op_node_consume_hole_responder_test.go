package nat

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/ip"
	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	natmod "github.com/astralp2p/astrald/mod/nat"
)

// note: consumeResponderRoute dispatches one query as caller and returns the caller's writer into the op's input.
// why: the responder hands the hole out only to the hole's peer, so the caller is the hole's peer.
func consumeResponderRoute(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) io.WriteCloser {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	in, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() { _ = in.Close() })
	return in
}

// note: consumeResponderSend writes objs to the op's input as the caller and fails the test on a write error.
// why: the op's input is a pipe, so a write parks until the op reads it; the deadline bounds that wait.
func consumeResponderSend(t *testing.T, in io.Writer, objs ...astral.Object) {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		sender := channel.NewSender(in)
		for _, obj := range objs {
			if err := sender.Send(obj); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("send to the op: %v", err)
		}
	case <-time.After(consumeAnswerWithin):
		t.Fatal("the op never read the caller's signals")
	}
}

// note: consumeResponderHole is the passive, non-pinging side of a hole over an in-memory packet pair.
func consumeResponderHole(t *testing.T, nonce astral.Nonce) *Hole {
	t.Helper()

	self, peer := astral.GenerateIdentity(), astral.GenerateIdentity()
	aConn, bConn := NewMemPacketPair()
	t.Cleanup(func() {
		_ = aConn.Close()
		_ = bConn.Close()
	})

	return NewHoleWithConn(natapi.Hole{
		Nonce:           nonce,
		ActiveIdentity:  peer,
		ActiveEndpoint:  natapi.Endpoint{IP: ip.IP(net.ParseIP("10.0.0.1").To4()), Port: 40000},
		PassiveIdentity: self,
		PassiveEndpoint: natapi.Endpoint{IP: ip.IP(net.ParseIP("10.0.0.2").To4()), Port: 40001},
	}, self, false, aConn)
}

// note: consumeResponderSignal is a caller's signal for pair.
func consumeResponderSignal(signal string, pair astral.Nonce) *natapi.ConsumeHoleSignal {
	return &natapi.ConsumeHoleSignal{Signal: astral.String8(signal), Pair: pair}
}

// note: consumeResponderCheckSignal fails unless obj is the signal want.
func consumeResponderCheckSignal(t *testing.T, obj astral.Object, want natapi.ConsumeHoleSignal) {
	t.Helper()
	got, ok := obj.(*natapi.ConsumeHoleSignal)
	if !ok || *got != want {
		t.Fatalf("the op answered %v; want %+v", obj, want)
	}
}

// note: checkErrorMessage fails unless obj is an error_message with text want.
func checkErrorMessage(t *testing.T, obj astral.Object, want string) {
	t.Helper()
	msg, ok := obj.(*astral.ErrorMessage)
	if !ok || msg.Error() != want {
		t.Fatalf("the op answered %v; want error_message %q", obj, want)
	}
}

func TestOpNodeConsumeHole_PairNotInPool(t *testing.T) {
	mod := newAdmittingModule(t, nil)
	w := newRecordingWriter()

	if err := route(t, mod.OpNodeConsumeHole, astral.GenerateIdentity(), "nat.node_consume_hole?pair=7", w); err != nil {
		t.Fatalf("route: %v", err)
	}
	answers := awaitAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	checkErrorMessage(t, answers[0], natmod.ErrHoleNotExists.Error())
}

func TestOpNodeConsumeHole_ZeroIdentityKeepsHoleInPool(t *testing.T) {
	hole := consumeResponderHole(t, 7)
	mod := newAdmittingModule(t, &oneIdentityDir{id: &astral.Identity{}}, hole)
	w := newRecordingWriter()

	if err := route(t, mod.OpNodeConsumeHole, astral.GenerateIdentity(), "nat.node_consume_hole?pair=7&identity=nobody", w); err != nil {
		t.Fatalf("route: %v", err)
	}
	answers := awaitAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	checkErrorMessage(t, answers[0], natmod.ErrUnknownIdentity.Error())
	if h, ok := mod.pool.Get(7); !ok || h != hole || !h.IsIdle() {
		t.Fatalf("pool holds %v (found %v); want the Idle hole", h, ok)
	}
}

func TestOpNodeConsumeHole_ResponderLocksAndHandsOutHole(t *testing.T) {
	hole := consumeResponderHole(t, 7)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := hole.StartKeepAlive(ctx); err != nil {
		t.Fatalf("start keepalive: %v", err)
	}
	mod := newAdmittingModule(t, nil, hole)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodeConsumeHole, hole.ActiveIdentity, "nat.node_consume_hole?pair=7", w)
	consumeResponderSend(t, in,
		consumeResponderSignal(natapi.ConsumeHoleSignalTypeLock, 7),
		consumeResponderSignal(natapi.ConsumeHoleSignalTypeTake, 7),
	)
	answers := awaitAnswers(t, w)

	if len(answers) != 3 {
		t.Fatalf("the op answered %v; want locked, taken and the hole", answers)
	}
	consumeResponderCheckSignal(t, answers[0], natapi.ConsumeHoleSignal{Signal: natapi.ConsumeHoleSignalTypeLocked, Pair: 7, Ok: true})
	consumeResponderCheckSignal(t, answers[1], natapi.ConsumeHoleSignal{Signal: natapi.ConsumeHoleSignalTypeTaken, Pair: 7, Ok: true})
	if h, ok := answers[2].(*natapi.Hole); !ok || h.Nonce != 7 {
		t.Fatalf("the op answered %v; want the nonce 7 hole", answers[2])
	}
	if !hole.IsLocked() {
		t.Errorf("hole state %v; want StateLocked (%v)", hole.State(), StateLocked)
	}
	if _, ok := mod.pool.Get(7); ok {
		t.Error("the pool holds the handed-out hole")
	}
}

func TestOpNodeConsumeHole_ResponderAnswersBusyHole(t *testing.T) {
	hole := consumeResponderHole(t, 7)
	if !hole.BeginLock() {
		t.Fatal("BeginLock on a new hole failed")
	}
	mod := newAdmittingModule(t, nil, hole)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodeConsumeHole, hole.ActiveIdentity, "nat.node_consume_hole?pair=7", w)
	consumeResponderSend(t, in, consumeResponderSignal(natapi.ConsumeHoleSignalTypeLock, 7))
	answers := awaitAnswers(t, w)

	if len(answers) != 2 {
		t.Fatalf("the op answered %v; want a failed locked signal and an error_message", answers)
	}
	consumeResponderCheckSignal(t, answers[0], natapi.ConsumeHoleSignal{
		Signal: natapi.ConsumeHoleSignalTypeLocked,
		Pair:   7,
		Ok:     false,
		Error:  astral.String8(natmod.ErrHoleBusy.Error()),
	})
	checkErrorMessage(t, answers[1], natmod.ErrHoleBusy.Error())
}

func TestOpNodeConsumeHole_ResponderTakeBeforeLockReturnsHole(t *testing.T) {
	hole := consumeResponderHole(t, 7)
	mod := newAdmittingModule(t, nil, hole)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodeConsumeHole, hole.ActiveIdentity, "nat.node_consume_hole?pair=7", w)
	consumeResponderSend(t, in, consumeResponderSignal(natapi.ConsumeHoleSignalTypeTake, 7))
	answers := awaitAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	checkErrorMessage(t, answers[0], "expected lock, got take")
	if h, ok := mod.pool.Get(7); !ok || h != hole || !h.IsIdle() {
		t.Fatalf("pool holds %v (found %v); want the Idle hole", h, ok)
	}
}

func TestOpNodeConsumeHole_ResponderMismatchedPairReturnsHole(t *testing.T) {
	hole := consumeResponderHole(t, 7)
	mod := newAdmittingModule(t, nil, hole)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodeConsumeHole, hole.ActiveIdentity, "nat.node_consume_hole?pair=7", w)
	consumeResponderSend(t, in, consumeResponderSignal(natapi.ConsumeHoleSignalTypeLock, 8))
	answers := awaitAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	checkErrorMessage(t, answers[0], fmt.Sprintf("mismatched pair id %v (expected %v)", astral.Nonce(8), astral.Nonce(7)))
	if h, ok := mod.pool.Get(7); !ok || h != hole || !h.IsIdle() {
		t.Fatalf("pool holds %v (found %v); want the Idle hole", h, ok)
	}
}
