package kcp

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/exonet"
	"github.com/astralp2p/astrald/mod/nodes"
)

// inboundNodes stands in for nodes.Module.
//
// why: the embedded nil interface satisfies nodes.Module without implementing
// it. Any method other than EstablishInboundLink panics, which is the assertion
// that acceptAll calls nothing else.
type inboundNodes struct {
	nodes.Module
	err error

	calls int
	ctx   context.Context
	conn  exonet.Conn
}

func (n *inboundNodes) EstablishInboundLink(ctx context.Context, conn exonet.Conn) error {
	n.calls++
	n.ctx = ctx
	n.conn = conn

	return n.err
}

type inboundCtxKey struct{}

// TestAcceptAllHandsConnToNodes pins that the handler establishes the inbound
// link and never asks the server to stop, whether or not the link succeeds.
func TestAcceptAllHandsConnToNodes(t *testing.T) {
	errLink := errors.New("link refused")

	for _, test := range []struct {
		name string
		err  error
	}{
		{"link error is returned", errLink},
		{"success returns nil", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &inboundNodes{err: test.err}
			mod := &Module{}
			mod.Nodes = fake

			ctx := context.WithValue(context.Background(), inboundCtxKey{}, "marker")
			var conn exonet.Conn = &WrappedConn{}

			stop, err := mod.acceptAll(ctx, conn)

			if stop {
				t.Error("acceptAll asked the server to stop")
			}
			if !errors.Is(err, test.err) {
				t.Errorf("err: got %v, want %v", err, test.err)
			}
			if fake.calls != 1 {
				t.Fatalf("EstablishInboundLink called %d times, want 1", fake.calls)
			}
			if fake.ctx.Value(inboundCtxKey{}) != "marker" {
				t.Error("EstablishInboundLink got a different context")
			}
			if fake.conn != conn {
				t.Error("EstablishInboundLink got a different conn")
			}
		})
	}
}

// TestRunWithListenOffReturnsOnContextDone pins that Run records its context,
// writes the configured listen flag, and returns nil once the context is done.
func TestRunWithListenOffReturnsOnContextDone(t *testing.T) {
	mod := loadModule(t, "listen: false\n")

	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	if err := mod.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if mod.ctx != ctx {
		t.Error("Run did not record its context")
	}

	assertFlag(t, "listen", mod.settings.Listen.Get(), flagPtr(astral.Bool(false)))
}

// TestModuleReportsDefaultListenPortAndName pins the port a default config
// listens on and the name the module reports.
func TestModuleReportsDefaultListenPortAndName(t *testing.T) {
	mod := loadModule(t, "")

	if got := mod.ListenPort(); got != 1792 {
		t.Errorf("ListenPort: got %d, want 1792", got)
	}
	if got := mod.String(); got != "kcp" {
		t.Errorf("String: got %q, want %q", got, "kcp")
	}
}

func flagPtr(v astral.Bool) *astral.Bool { return &v }
