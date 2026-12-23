package src

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// opRig drives one bip137sig op over a pipe: send writes objects into the op and
// receive reads the op's answers back. reported holds the op's own outcome.
type opRig struct {
	name     string
	send     channel.Sender
	receive  channel.Receiver
	reported chan error
}

// rigConfig collects what a rigOption changes about one rig.
type rigConfig struct {
	args     map[string]string
	sendOpts []channel.ConfigFunc
	recvOpts []channel.ConfigFunc
}

// rigOption adjusts how startOp wires the client side of the pipe.
type rigOption func(*rigConfig)

// withArgs adds query arguments for the op.
func withArgs(args map[string]string) rigOption {
	return func(c *rigConfig) {
		for k, v := range args {
			c.args[k] = v
		}
	}
}

// withJSONInput makes the op read JSON and the client send JSON.
//
// why: the binary encoding refuses some malformed objects, such as a 5-byte
// Entropy, so JSON is the only route by which they reach the op.
func withJSONInput() rigOption {
	return func(c *rigConfig) {
		c.args["in"] = channel.JSON
		c.sendOpts = append(c.sendOpts, channel.WithOutputFormat(channel.JSON))
	}
}

// startOp routes one query named name against opFunc on a bare Module.
//
// why: the ops read no module state before their channel loop, so no dependency
// has to be stubbed; the pipe is unbuffered, so every receive below observes one send.
func startOp(t *testing.T, name string, opFunc any, opts ...rigOption) *opRig {
	t.Helper()

	cfg := &rigConfig{args: map[string]string{}}
	for _, opt := range opts {
		opt(cfg)
	}

	op, err := routing.NewOp(opFunc)
	if err != nil {
		t.Fatalf("new op %s: %v", name, err)
	}

	reported := make(chan error, 1)
	op.LogFunc = func(r *routing.Report) { reported <- r.Err }

	outReader, outWriter := io.Pipe()
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, name, cfg.args))

	in, err := op.RouteQuery(astral.NewContext(nil), q, outWriter)
	if err != nil {
		t.Fatalf("route %s: %v", name, err)
	}

	t.Cleanup(func() {
		in.Close()
		outReader.Close()
	})

	return &opRig{
		name:     name,
		send:     channel.NewSender(in, cfg.sendOpts...),
		receive:  channel.NewReceiver(outReader, cfg.recvOpts...),
		reported: reported,
	}
}

// sendOne writes one object into the op, failing the test on a send error.
func (rig *opRig) sendOne(t *testing.T, object astral.Object) {
	t.Helper()

	if err := rig.send.Send(object); err != nil {
		t.Fatalf("send %s: %v", object.ObjectType(), err)
	}
}

// receiveOne reads one object from the op, failing the test on a stalled or
// broken stream.
func (rig *opRig) receiveOne(t *testing.T) astral.Object {
	t.Helper()

	type result struct {
		object astral.Object
		err    error
	}
	done := make(chan result, 1)
	go func() {
		object, err := rig.receive.Receive()
		done <- result{object: object, err: err}
	}()

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("receive: %v (op returned: %v)", r.err, rig.opError())
			return nil
		}
		return r.object
	case <-time.After(10 * time.Second):
		t.Fatalf("%s sent nothing", rig.name)
		return nil
	}
}

// opError reports the op's own outcome. A missing outcome is an op that never returned.
func (rig *opRig) opError() error {
	select {
	case err := <-rig.reported:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("op did not return")
	}
}
