package objects

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// recordingSender records every object passed to Send.
type recordingSender struct {
	sent []astral.Object
	err  error
}

func (s *recordingSender) Send(o astral.Object) error {
	s.sent = append(s.sent, o)
	return s.err
}

// countingReceiver wraps a Receiver, counts Receive calls, and—after a cap—forces io.EOF
// so a regression (an infinite re-read loop) terminates instead of hanging the test.
type countingReceiver struct {
	inner channel.Receiver
	cap   int
	calls int
}

func (c *countingReceiver) Receive() (astral.Object, error) {
	c.calls++
	if c.calls > c.cap {
		return nil, io.EOF
	}
	return c.inner.Receive()
}

// scriptedReceiver returns predefined (object, error) steps, then io.EOF.
type scriptedReceiver struct {
	steps []struct {
		obj astral.Object
		err error
	}
	i int
}

func (s *scriptedReceiver) Receive() (astral.Object, error) {
	if s.i >= len(s.steps) {
		return nil, io.EOF
	}
	st := s.steps[s.i]
	s.i++
	return st.obj, st.err
}

// canonicalUnknownType builds a CanonicalReceiver positioned on an unknown object type.
// Its first Receive returns ErrStreamCorrupted+ErrBlueprintNotFound and latches it, so
// every subsequent Receive returns the same error without consuming the reader — exactly
// the condition that made OpEcho spin.
func canonicalUnknownType(t *testing.T) channel.Receiver {
	t.Helper()
	var buf bytes.Buffer
	if _, err := (astral.Stamp{}).WriteTo(&buf); err != nil {
		t.Fatalf("stamp: %v", err)
	}
	if _, err := astral.ObjectType("unregistered.x.for.op_echo").WriteTo(&buf); err != nil {
		t.Fatalf("type: %v", err)
	}
	return channel.NewCanonicalReceiver(&buf)
}

// TestEcho_LatchedStreamError_Lenient_DoesNotSpin is the regression test for the live hang:
// a latching receiver returns ErrStreamCorrupted on every Receive, and lenient echo used to
// `continue` on it forever (100% CPU). The fix must stop after the first read.
func TestEcho_LatchedStreamError_Lenient_DoesNotSpin(t *testing.T) {
	rcv := &countingReceiver{inner: canonicalUnknownType(t), cap: 100}
	ch := &channel.Channel{Receiver: rcv, Sender: &recordingSender{}}

	done := make(chan error, 1)
	go func() { done <- echo(ch, opEchoArgs{}) }() // Strict=false (lenient)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("echo returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("echo did not return: spinning on latched stream error (Receive called %d times)", rcv.calls)
	}

	if rcv.calls != 1 {
		t.Fatalf("echo re-read the latched error %d times; want exactly 1 (must stop on ErrStreamCorrupted)", rcv.calls)
	}
}

// TestEcho_LatchedStreamError_Strict_ReportsInBand checks that strict mode surfaces the
// corruption to the peer (one error_message) and then stops, instead of spinning.
func TestEcho_LatchedStreamError_Strict_ReportsInBand(t *testing.T) {
	rcv := &countingReceiver{inner: canonicalUnknownType(t), cap: 100}
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	done := make(chan error, 1)
	go func() { done <- echo(ch, opEchoArgs{Strict: true}) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("echo returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("echo did not return in strict mode (Receive called %d times)", rcv.calls)
	}

	if rcv.calls != 1 {
		t.Fatalf("strict echo re-read the latched error %d times; want exactly 1", rcv.calls)
	}
	if len(snd.sent) != 1 {
		t.Fatalf("strict echo sent %d objects; want 1 in-band error", len(snd.sent))
	}
	if got := snd.sent[0].ObjectType(); got != (astral.ErrorMessage{}).ObjectType() {
		t.Fatalf("strict echo sent %q; want an error_message", got)
	}
}

// TestEcho_RelaysObjectsThenEOF guards the happy path through the extracted loop: objects
// are echoed back and a clean io.EOF ends the relay with a nil error.
func TestEcho_RelaysObjectsThenEOF(t *testing.T) {
	want := astral.NewError("payload")
	rcv := &scriptedReceiver{steps: []struct {
		obj astral.Object
		err error
	}{
		{obj: want},
		{err: io.EOF},
	}}
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if len(snd.sent) != 1 || snd.sent[0] != want {
		t.Fatalf("echo relayed %d objects; want exactly the received one", len(snd.sent))
	}
}

// note: opEchoReceiver scripts a receiver that yields objs in order, then io.EOF.
func opEchoReceiver(objs ...astral.Object) *scriptedReceiver {
	rcv := &scriptedReceiver{}
	for _, obj := range objs {
		rcv.steps = append(rcv.steps, struct {
			obj astral.Object
			err error
		}{obj: obj})
	}
	return rcv
}

// note: opEchoSentTypes lists the object types a recordingSender received, in order.
func opEchoSentTypes(snd *recordingSender) []string {
	var types []string
	for _, obj := range snd.sent {
		types = append(types, obj.ObjectType())
	}
	return types
}

// note: Only keeps the listed types and drops every other type.
func TestEcho_OnlyRelaysListedTypes(t *testing.T) {
	only := "string8"
	snd := &recordingSender{}
	ch := &channel.Channel{
		Receiver: opEchoReceiver(astral.NewString8("a"), astral.NewUint64(7)),
		Sender:   snd,
	}

	if err := echo(ch, opEchoArgs{Only: &only}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if got := opEchoSentTypes(snd); !slices.Equal(got, []string{"string8"}) {
		t.Fatalf("echo with Only=string8 sent %v; want [string8]", got)
	}
}

// note: Except drops the listed types and relays every other type.
func TestEcho_ExceptDropsListedTypes(t *testing.T) {
	except := "string8"
	snd := &recordingSender{}
	ch := &channel.Channel{
		Receiver: opEchoReceiver(astral.NewString8("a"), astral.NewUint64(7)),
		Sender:   snd,
	}

	if err := echo(ch, opEchoArgs{Except: &except}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if got := opEchoSentTypes(snd); !slices.Equal(got, []string{"uint64"}) {
		t.Fatalf("echo with Except=string8 sent %v; want [uint64]", got)
	}
}

// note: the Stop type ends the relay without being relayed, and nothing after it is read.
func TestEcho_StopTypeEndsTheRelay(t *testing.T) {
	rcv := opEchoReceiver(astral.NewString8("a"), &astral.EOS{}, astral.NewString8("b"))
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{Stop: "eos"}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if got := opEchoSentTypes(snd); !slices.Equal(got, []string{"string8"}) {
		t.Fatalf("echo with Stop=eos sent %v; want [string8]", got)
	}
	if rcv.i != 2 {
		t.Fatalf("echo read %d objects; want 2 (nothing after the stop type)", rcv.i)
	}
}

// note: lenient mode skips an object whose blueprint is missing and keeps relaying.
func TestEcho_LenientSkipsMissingBlueprint(t *testing.T) {
	rcv := &scriptedReceiver{steps: []struct {
		obj astral.Object
		err error
	}{
		{err: fmt.Errorf("decode: %w", astral.ErrBlueprintNotFound)},
		{obj: astral.NewString8("a")},
	}}
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if got := opEchoSentTypes(snd); !slices.Equal(got, []string{"string8"}) {
		t.Fatalf("lenient echo sent %v; want [string8]", got)
	}
}

// note: strict mode answers a missing blueprint with one in-band error and ends the relay.
func TestEcho_StrictReportsMissingBlueprint(t *testing.T) {
	rcv := &scriptedReceiver{steps: []struct {
		obj astral.Object
		err error
	}{
		{err: fmt.Errorf("decode: %w", astral.ErrBlueprintNotFound)},
		{obj: astral.NewString8("a")},
	}}
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{Strict: true}); err != nil {
		t.Fatalf("echo returned error: %v", err)
	}
	if len(snd.sent) != 1 {
		t.Fatalf("strict echo sent %d objects; want 1 in-band error", len(snd.sent))
	}
	msg, ok := snd.sent[0].(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("strict echo sent %T; want *astral.ErrorMessage", snd.sent[0])
	}
	if !strings.Contains(msg.Error(), astral.ErrBlueprintNotFound.Error()) {
		t.Fatalf("strict echo sent %q; want it to name %q", msg.Error(), astral.ErrBlueprintNotFound)
	}
	if rcv.i != 1 {
		t.Fatalf("strict echo read %d steps; want 1", rcv.i)
	}
}

// note: a receive error other than io.EOF, stream corruption or a missing blueprint ends the relay with that error.
func TestEcho_ReturnsReceiveError(t *testing.T) {
	want := errors.New("x")
	rcv := &scriptedReceiver{steps: []struct {
		obj astral.Object
		err error
	}{
		{err: want},
	}}
	snd := &recordingSender{}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{}); !errors.Is(err, want) {
		t.Fatalf("echo returned %v; want %v", err, want)
	}
	if len(snd.sent) != 0 {
		t.Fatalf("echo sent %d objects after a receive error; want 0", len(snd.sent))
	}
}

// note: a failed send ends the relay with the send error.
func TestEcho_ReturnsSendError(t *testing.T) {
	want := errors.New("z")
	rcv := opEchoReceiver(astral.NewString8("a"), astral.NewString8("b"))
	snd := &recordingSender{err: want}
	ch := &channel.Channel{Receiver: rcv, Sender: snd}

	if err := echo(ch, opEchoArgs{}); !errors.Is(err, want) {
		t.Fatalf("echo returned %v; want %v", err, want)
	}
	if len(snd.sent) != 1 || rcv.i != 1 {
		t.Fatalf("echo sent %d and read %d objects; want 1 and 1 (stop at the first failed send)", len(snd.sent), rcv.i)
	}
}
