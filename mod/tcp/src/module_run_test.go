package tcp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// inboundNodes is a nodes module that answers EstablishInboundLink with a fixed
// error and keeps the conn it was handed.
//
// why: the embedded nil interface satisfies nodesmod.Module without
// implementing it. Any method other than EstablishInboundLink panics, which is
// the assertion that acceptAll touches nothing else in the nodes module.
type inboundNodes struct {
	nodesmod.Module
	err   error
	conns *[]exonetmod.Conn
}

func (n inboundNodes) EstablishInboundLink(_ context.Context, conn exonetmod.Conn) error {
	*n.conns = append(*n.conns, conn)
	return n.err
}

// inboundConn is a conn handed to acceptAll; it is never read or written.
type inboundConn struct {
	exonetmod.Conn
}

// TestAcceptAllReturnsLinkError pins that acceptAll hands the conn to the nodes
// module, never asks the listener to stop, and returns the link error as is.
func TestAcceptAllReturnsLinkError(t *testing.T) {
	errLink := errors.New("link refused")

	var tests = []struct {
		name string
		err  error
	}{
		{"link established", nil},
		{"link refused", errLink},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var conns []exonetmod.Conn
			mod := &Module{}
			mod.Nodes = inboundNodes{err: test.err, conns: &conns}
			conn := &inboundConn{}

			stop, err := mod.acceptAll(context.Background(), conn)

			if stop {
				t.Error("shouldStop = true; want false")
			}
			if err != test.err {
				t.Errorf("err = %v; want %v", err, test.err)
			}
			if len(conns) != 1 || conns[0] != exonetmod.Conn(conn) {
				t.Errorf("EstablishInboundLink got %v; want the accepted conn once", conns)
			}
		})
	}
}

// TestRunWithListenOffReturnsOnCancel pins that Run applies listen=false from
// the config, starts no server, and returns nil once its context ends.
func TestRunWithListenOffReturnsOnCancel(t *testing.T) {
	mod := loadModule(t, "listen: false\n")

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- mod.Run(ctx) }()

	cancel()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Run = %v; want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}

	if listen := mod.settings.Listen.Get(); listen == nil || *listen {
		t.Errorf("listen = %v; want false", listen)
	}
	if mod.server.Running() {
		t.Error("a server is running with listen off")
	}
}

// TestModuleString pins the module's name.
func TestModuleString(t *testing.T) {
	if got := (&Module{}).String(); got != "tcp" {
		t.Errorf("String = %q; want tcp", got)
	}
}
