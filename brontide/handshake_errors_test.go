package brontide

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
)

var errHandshakeErrorsWrite = errors.New("handshake errors: write failed")

// handshakeErrorsCloser counts Close calls on a transport and forwards them when the transport is an io.Closer.
type handshakeErrorsCloser struct {
	io.ReadWriter
	closes atomic.Uint64
}

func (c *handshakeErrorsCloser) Close() error {
	c.closes.Add(1)
	if closer, ok := c.ReadWriter.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// handshakeErrorsFailingWriter reads from r and fails every Write with err.
type handshakeErrorsFailingWriter struct {
	r   io.Reader
	err error
}

func (w handshakeErrorsFailingWriter) Read(p []byte) (int, error) {
	return w.r.Read(p)
}

func (w handshakeErrorsFailingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func handshakeErrorsCheckClosedOnce(t *testing.T, c *handshakeErrorsCloser) {
	t.Helper()
	if n := c.closes.Load(); n != 1 {
		t.Fatalf("transport Close calls = %d, want 1", n)
	}
}

// handshakeErrorsStartActive runs ActiveHandshake on conn in a goroutine.
func handshakeErrorsStartActive(conn io.ReadWriteCloser, local *btcec.PrivateKey, remote *btcec.PublicKey) <-chan handshakeResult {
	ch := make(chan handshakeResult, 1)
	go func() {
		c, err := ActiveHandshake(conn, local, remote)
		ch <- handshakeResult{c, err}
	}()
	return ch
}

func handshakeErrorsAwaitActive(t *testing.T, ch <-chan handshakeResult) handshakeResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(pipeTimeout):
		t.Fatal("ActiveHandshake did not return in time")
		return handshakeResult{}
	}
}

// handshakeErrorsStartPassive runs PassiveHandshake on conn in a goroutine.
func handshakeErrorsStartPassive(conn io.ReadWriteCloser, local *btcec.PrivateKey) <-chan handshakeResult {
	ch := make(chan handshakeResult, 1)
	go func() {
		c, err := PassiveHandshake(conn, local)
		ch <- handshakeResult{c, err}
	}()
	return ch
}

// handshakeErrorsAnswerActOne reads act one from conn as the responder and returns the responder's act two.
func handshakeErrorsAnswerActOne(t *testing.T, conn io.Reader, responder *Machine) [ActTwoSize]byte {
	t.Helper()
	var actOne [ActOneSize]byte
	if _, err := io.ReadFull(conn, actOne[:]); err != nil {
		t.Fatalf("read act one: %v", err)
	}
	if err := responder.RecvActOne(actOne); err != nil {
		t.Fatalf("RecvActOne: %v", err)
	}
	actTwo, err := responder.GenActTwo()
	if err != nil {
		t.Fatalf("GenActTwo: %v", err)
	}
	return actTwo
}

// handshakeErrorsSendActOne writes the initiator's act one to conn and reads act two back.
func handshakeErrorsSendActOne(t *testing.T, conn io.ReadWriter, initiator *Machine) [ActTwoSize]byte {
	t.Helper()
	actOne, err := initiator.GenActOne()
	if err != nil {
		t.Fatalf("GenActOne: %v", err)
	}
	if _, err := conn.Write(actOne[:]); err != nil {
		t.Fatalf("write act one: %v", err)
	}
	var actTwo [ActTwoSize]byte
	if _, err := io.ReadFull(conn, actTwo[:]); err != nil {
		t.Fatalf("read act two: %v", err)
	}
	return actTwo
}

func TestActiveHandshakeActThreeWriteError(t *testing.T) {
	_, responder, kI, kR := newTestMachines(t)
	a, b := newDeadlinePipe(t)
	wrapped := &handshakeErrorsCloser{ReadWriter: a}

	active := handshakeErrorsStartActive(wrapped, kI, kR.PubKey())

	actTwo := handshakeErrorsAnswerActOne(t, b, responder)
	if _, err := b.Write(actTwo[:]); err != nil {
		t.Fatalf("write act two: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	res := handshakeErrorsAwaitActive(t, active)
	if res.conn != nil || !errors.Is(res.err, io.ErrClosedPipe) {
		t.Fatalf("ActiveHandshake with the responder gone before act three = (%v, %v), want (nil, %v)", res.conn, res.err, io.ErrClosedPipe)
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}

func TestActiveHandshakeActTwoInvalidVersion(t *testing.T) {
	_, responder, kI, kR := newTestMachines(t)
	a, b := newDeadlinePipe(t)
	wrapped := &handshakeErrorsCloser{ReadWriter: a}

	active := handshakeErrorsStartActive(wrapped, kI, kR.PubKey())

	actTwo := handshakeErrorsAnswerActOne(t, b, responder)
	actTwo[0] = 1
	if _, err := b.Write(actTwo[:]); err != nil {
		t.Fatalf("write act two: %v", err)
	}

	const want = "act two: invalid handshake version"
	res := handshakeErrorsAwaitActive(t, active)
	if res.conn != nil || res.err == nil || !strings.Contains(res.err.Error(), want) {
		t.Fatalf("ActiveHandshake with act two version 1 = (%v, %v), want (nil, error containing %q)", res.conn, res.err, want)
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}

func TestActiveHandshakeActOneWriteError(t *testing.T) {
	kI, kR := newTestKey(t), newTestKey(t)
	wrapped := &handshakeErrorsCloser{ReadWriter: handshakeErrorsFailingWriter{
		r:   bytes.NewReader(nil),
		err: errHandshakeErrorsWrite,
	}}

	c, err := ActiveHandshake(wrapped, kI, kR.PubKey())
	if c != nil || !errors.Is(err, errHandshakeErrorsWrite) {
		t.Fatalf("ActiveHandshake over a failing transport = (%v, %v), want (nil, %v)", c, err, errHandshakeErrorsWrite)
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}

// note: the PassiveHandshake tests assert the cause only; the remote address in the message is empty at every call site (passive.go:54).

func TestPassiveHandshakeActThreeReadError(t *testing.T) {
	initiator, _, _, kR := newTestMachines(t)
	a, b := newDeadlinePipe(t)
	wrapped := &handshakeErrorsCloser{ReadWriter: b}

	passive := handshakeErrorsStartPassive(wrapped, kR)

	handshakeErrorsSendActOne(t, a, initiator)
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	res := awaitPassive(t, passive)
	if res.conn != nil || res.err == nil || !strings.Contains(res.err.Error(), io.EOF.Error()) {
		t.Fatalf("PassiveHandshake with the initiator gone before act three = (%v, %v), want (nil, error containing %q)", res.conn, res.err, io.EOF.Error())
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}

func TestPassiveHandshakeActTwoWriteError(t *testing.T) {
	initiator, _, _, kR := newTestMachines(t)
	actOne, err := initiator.GenActOne()
	if err != nil {
		t.Fatalf("GenActOne: %v", err)
	}
	wrapped := &handshakeErrorsCloser{ReadWriter: handshakeErrorsFailingWriter{
		r:   bytes.NewReader(actOne[:]),
		err: errHandshakeErrorsWrite,
	}}

	c, err := PassiveHandshake(wrapped, kR)
	if c != nil || err == nil || !strings.Contains(err.Error(), errHandshakeErrorsWrite.Error()) {
		t.Fatalf("PassiveHandshake over a transport failing act two = (%v, %v), want (nil, error containing %q)", c, err, errHandshakeErrorsWrite.Error())
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}

func TestPassiveHandshakeActThreeInvalidVersion(t *testing.T) {
	initiator, _, _, kR := newTestMachines(t)
	a, b := newDeadlinePipe(t)
	wrapped := &handshakeErrorsCloser{ReadWriter: b}

	passive := handshakeErrorsStartPassive(wrapped, kR)

	actTwo := handshakeErrorsSendActOne(t, a, initiator)
	if err := initiator.RecvActTwo(actTwo); err != nil {
		t.Fatalf("RecvActTwo: %v", err)
	}
	actThree, err := initiator.GenActThree()
	if err != nil {
		t.Fatalf("GenActThree: %v", err)
	}
	actThree[0] = 1
	if _, err := a.Write(actThree[:]); err != nil {
		t.Fatalf("write act three: %v", err)
	}

	const want = "act three: invalid handshake version"
	res := awaitPassive(t, passive)
	if res.conn != nil || res.err == nil || !strings.Contains(res.err.Error(), want) {
		t.Fatalf("PassiveHandshake with act three version 1 = (%v, %v), want (nil, error containing %q)", res.conn, res.err, want)
	}
	handshakeErrorsCheckClosedOnce(t, wrapped)
}
