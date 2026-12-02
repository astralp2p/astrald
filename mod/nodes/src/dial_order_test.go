package nodes

import (
	"context"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

func TestRecvRowClosedInput(t *testing.T) {
	in := make(chan *nodes.EndpointWithTTL)
	close(in)

	e, ok := recvRow(context.Background(), in)
	if e != nil || ok {
		t.Errorf("recvRow(closed) = (%v, %v); want (nil, false)", e, ok)
	}
}

func TestRecvRowCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in := make(chan *nodes.EndpointWithTTL)

	e, ok := recvRow(ctx, in)
	if e != nil || ok {
		t.Errorf("recvRow(cancelled) = (%v, %v); want (nil, false)", e, ok)
	}
}

func TestRecvRowHeldRow(t *testing.T) {
	want := &nodes.EndpointWithTTL{}
	in := make(chan *nodes.EndpointWithTTL, 1)
	in <- want

	e, ok := recvRow(context.Background(), in)
	if e != want || !ok {
		t.Errorf("recvRow(held) = (%v, %v); want (%v, true)", e, ok, want)
	}
}

func TestSendRowCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// note: an unbuffered out with no reader leaves only the ctx case ready.
	out := make(chan *dialRow)

	if sendRow(ctx, out, &dialRow{}) {
		t.Error("sendRow with a cancelled ctx and no reader = true; want false")
	}
}

func TestCollectRowsWindowExpires(t *testing.T) {
	// why: the deadline bounds the wait if the window timer never fires.
	ctx, cancel := astral.NewContext(context.Background()).WithTimeout(10 * time.Second)
	defer cancel()
	in := make(chan *nodes.EndpointWithTTL)

	rows, open := collectRows(ctx, in, time.Millisecond)
	if rows != nil || !open {
		t.Errorf("collectRows(window expired) = (%v, %v); want (nil, true)", rows, open)
	}
}
