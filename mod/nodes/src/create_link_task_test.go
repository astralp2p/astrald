package nodes

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

// closeTrackingConn records whether it was closed.
type closeTrackingConn struct {
	exonetmod.Conn
	closed atomic.Bool
}

func (c *closeTrackingConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// TestNewCreateLinkTaskKeepsTargetAndEndpoint: the constructor keeps its target
// and endpoint and names the task nodes.create_link.
func TestNewCreateLinkTaskKeepsTargetAndEndpoint(t *testing.T) {
	mod := &Module{}
	target := astral.GenerateIdentity()
	ep := mustTCP(t, "192.0.2.1:1791")

	task, ok := mod.NewCreateLinkTask(target, ep).(*CreateLinkTask)
	if !ok {
		t.Fatal("NewCreateLinkTask returned a task that is not a *CreateLinkTask")
	}

	if task.Target != target {
		t.Errorf("Target = %v; want %v", task.Target, target)
	}
	if task.Endpoint != exonetapi.Endpoint(ep) {
		t.Errorf("Endpoint = %v; want %v", task.Endpoint, ep)
	}
	if got := task.String(); got != "nodes.create_link" {
		t.Errorf("String() = %q; want nodes.create_link", got)
	}
	if info, err := task.Result(); info != nil || err != nil {
		t.Errorf("Result() before Run = (%v, %v); want (nil, nil)", info, err)
	}
}

// TestCreateLinkTaskRunReturnsDialError: a failed dial is returned by Run and
// held by Result.
func TestCreateLinkTaskRunReturnsDialError(t *testing.T) {
	errDial := errors.New("connection refused")
	mod := &Module{}
	mod.Exonet = &stubExonet{dial: func(*astral.Context, exonetapi.Endpoint) (exonetmod.Conn, error) {
		return nil, errDial
	}}
	task := mod.NewCreateLinkTask(astral.GenerateIdentity(), mustTCP(t, "192.0.2.1:1791"))

	err := task.Run(astral.NewContext(context.Background()))

	if !errors.Is(err, errDial) {
		t.Fatalf("Run = %v; want %v", err, errDial)
	}
	info, rerr := task.Result()
	if info != nil || !errors.Is(rerr, errDial) {
		t.Fatalf("Result() = (%v, %v); want (nil, %v)", info, rerr, errDial)
	}
}

// TestCreateLinkTaskRunClosesConnWhenHandshakeStalls: a peer that never
// answers the handshake ends Run with an error when the context expires, closes
// the connection and leaves no link info.
func TestCreateLinkTaskRunClosesConnWhenHandshakeStalls(t *testing.T) {
	s := newBasicTestStrategy(t, nil)
	conn := &closeTrackingConn{Conn: silentPeer(t)}
	s.mod.Exonet = &stubExonet{dial: func(*astral.Context, exonetapi.Endpoint) (exonetmod.Conn, error) {
		return conn, nil
	}}
	task := s.mod.NewCreateLinkTask(s.target, mustTCP(t, "192.0.2.1:1791"))

	ctx, cancel := astral.NewContext(context.Background()).WithTimeout(testRowBudget)
	defer cancel()
	err := task.Run(ctx)

	if err == nil {
		t.Fatal("Run returned nil; want the handshake failure")
	}
	if !conn.closed.Load() {
		t.Error("the connection is still open after Run failed")
	}
	info, rerr := task.Result()
	if info != nil || rerr == nil {
		t.Fatalf("Result() = (%v, %v); want (nil, an error)", info, rerr)
	}
}

// TestCreateLinkTaskRunEstablishesLink: a dial that reaches a node that accepts
// the link ends Run with nil, and Result holds the pooled link's info.
func TestCreateLinkTaskRunEstablishesLink(t *testing.T) {
	from, to := newLinkEnd(t), newLinkEnd(t)
	from.mod.Exonet = &stubExonet{dial: func(*astral.Context, exonetapi.Endpoint) (exonetmod.Conn, error) {
		return to.pipeTo(t), nil
	}}
	task := from.mod.NewCreateLinkTask(to.id, mustTCP(t, "192.0.2.1:1791"))

	ctx, cancel := astral.NewContext(context.Background()).WithTimeout(settleTimeout)
	defer cancel()
	if err := task.Run(ctx); err != nil {
		t.Fatalf("Run = %v; want nil", err)
	}

	info, err := task.Result()
	if err != nil || info == nil {
		t.Fatalf("Result() = (%v, %v); want link info", info, err)
	}
	if !info.RemoteIdentity.IsEqual(to.id) {
		t.Errorf("RemoteIdentity = %v; want %v", info.RemoteIdentity, to.id)
	}
	if from.find(info.ID) == nil {
		t.Error("the dialer's pool does not hold the link Result names")
	}
}
