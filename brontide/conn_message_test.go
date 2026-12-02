package brontide

import (
	"errors"
	"io"
	"math"
	"testing"
	"time"
)

type connMessageReadResult struct {
	msg []byte
	err error
}

func connMessageReadAsync(c *Conn) <-chan connMessageReadResult {
	ch := make(chan connMessageReadResult, 1)
	go func() {
		msg, err := c.ReadNextMessage()
		ch <- connMessageReadResult{msg, err}
	}()
	return ch
}

func connMessageAwaitRead(t *testing.T, ch <-chan connMessageReadResult) connMessageReadResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(pipeTimeout):
		t.Fatal("ReadNextMessage did not return in time")
		return connMessageReadResult{}
	}
}

func TestConnReadNextMessageReturnsPayload(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	written := writeAsync(ca, []byte("hi"))

	msg, err := cb.ReadNextMessage()
	if err != nil || string(msg) != "hi" {
		t.Fatalf("ReadNextMessage = (%q, %v), want (%q, nil)", msg, err, "hi")
	}
	if res := awaitWrite(t, written); res.n != 2 || res.err != nil {
		t.Fatalf("Write(hi) = (%d, %v), want (2, nil)", res.n, res.err)
	}
}

func TestConnReadNextHeaderReturnsLengthWithMAC(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	written := writeAsync(ca, []byte("hello"))

	n, err := cb.ReadNextHeader()
	if err != nil || n != 5+macSize {
		t.Fatalf("ReadNextHeader = (%d, %v), want (%d, nil)", n, err, 5+macSize)
	}

	body, err := cb.ReadNextBody(make([]byte, n))
	if err != nil || string(body) != "hello" {
		t.Fatalf("ReadNextBody = (%q, %v), want (%q, nil)", body, err, "hello")
	}
	if res := awaitWrite(t, written); res.n != 5 || res.err != nil {
		t.Fatalf("Write(hello) = (%d, %v), want (5, nil)", res.n, res.err)
	}
}

func TestConnReadNextBodyAfterHeaderReturnsPayload(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	written := writeAsync(ca, []byte("hello"))

	n, err := cb.ReadNextHeader()
	if err != nil {
		t.Fatalf("ReadNextHeader: %v", err)
	}
	body, err := cb.ReadNextBody(make([]byte, n))
	if err != nil || string(body) != "hello" {
		t.Fatalf("ReadNextBody = (%q, %v), want (%q, nil)", body, err, "hello")
	}
	if res := awaitWrite(t, written); res.err != nil {
		t.Fatalf("Write(hello): %v", res.err)
	}

	// note: a second message proves ReadNextBody consumed exactly one record.
	written = writeAsync(ca, []byte("again"))
	msg, err := cb.ReadNextMessage()
	if err != nil || string(msg) != "again" {
		t.Fatalf("ReadNextMessage after ReadNextBody = (%q, %v), want (%q, nil)", msg, err, "again")
	}
	if res := awaitWrite(t, written); res.err != nil {
		t.Fatalf("Write(again): %v", res.err)
	}
}

func TestConnWriteMessageRejectsOversizedPayload(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	err := ca.WriteMessage(make([]byte, math.MaxUint16+1))
	if !errors.Is(err, ErrMaxMessageLengthExceeded) {
		t.Fatalf("WriteMessage(%d bytes) error = %v, want %v", math.MaxUint16+1, err, ErrMaxMessageLengthExceeded)
	}

	// why: Flush with nothing buffered never touches the pipe, so a queued record would surface here.
	if n, err := ca.Flush(); n != 0 || err != nil {
		t.Fatalf("Flush after a rejected WriteMessage = (%d, %v), want (0, nil)", n, err)
	}

	written := writeAsync(ca, []byte("x"))
	msg, err := cb.ReadNextMessage()
	if err != nil || string(msg) != "x" {
		t.Fatalf("first message on the wire = (%q, %v), want (%q, nil)", msg, err, "x")
	}
	if res := awaitWrite(t, written); res.err != nil {
		t.Fatalf("Write(x): %v", res.err)
	}
}

func TestConnFlushWritesBufferedMessage(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	if err := ca.WriteMessage([]byte("abc")); err != nil {
		t.Fatalf("WriteMessage(abc): %v", err)
	}

	read := connMessageReadAsync(cb)

	n, err := ca.Flush()
	if n != 3 || err != nil {
		t.Fatalf("Flush = (%d, %v), want (3, nil)", n, err)
	}
	res := connMessageAwaitRead(t, read)
	if res.err != nil || string(res.msg) != "abc" {
		t.Fatalf("peer ReadNextMessage = (%q, %v), want (%q, nil)", res.msg, res.err, "abc")
	}
}

func TestConnReadNextMessagePeerClosed(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	if err := ca.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	msg, err := cb.ReadNextMessage()
	if !errors.Is(err, io.EOF) {
		t.Fatalf("ReadNextMessage after the peer closed = (%q, %v), want %v", msg, err, io.EOF)
	}
}

func TestConnWriteAfterFailedFlushReportsNotFlushed(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	if err := cb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if n, err := ca.Write([]byte("a")); n != 0 || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Write(a) to a closed peer = (%d, %v), want (0, %v)", n, err, io.ErrClosedPipe)
	}
	// note: the failed flush leaves the header of "a" pending, and the machine buffers one message only.
	if n, err := ca.Write([]byte("b")); n != 0 || !errors.Is(err, ErrMessageNotFlushed) {
		t.Fatalf("Write(b) with a pending message = (%d, %v), want (0, %v)", n, err, ErrMessageNotFlushed)
	}
	if n, err := ca.Write(make([]byte, math.MaxUint16+10)); n != 0 || !errors.Is(err, ErrMessageNotFlushed) {
		t.Fatalf("Write(%d bytes) with a pending message = (%d, %v), want (0, %v)", math.MaxUint16+10, n, err, ErrMessageNotFlushed)
	}
}

func TestConnWriteChunkFlushError(t *testing.T) {
	ca, cb, _, _ := newConnPair(t)

	if err := cb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if n, err := ca.Write(make([]byte, math.MaxUint16+10)); n != 0 || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Write(%d bytes) to a closed peer = (%d, %v), want (0, %v)", math.MaxUint16+10, n, err, io.ErrClosedPipe)
	}
}
