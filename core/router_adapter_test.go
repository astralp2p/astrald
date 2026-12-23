package core

import (
	"errors"
	"io"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// idRecordingNode is an astral.Node that records the identity of the context
// each query is routed with.
type idRecordingNode struct {
	id    *astral.Identity
	seen  []*astral.Identity
	calls int
	err   error
}

func (n *idRecordingNode) Identity() *astral.Identity { return n.id }

func (n *idRecordingNode) RouteQuery(ctx *astral.Context, _ *astral.InFlightQuery, _ io.WriteCloser) (io.WriteCloser, error) {
	n.calls++
	n.seen = append(n.seen, ctx.Identity())
	if n.err != nil {
		return nil, n.err
	}
	return discard{}, nil
}

func routeAdapterQuery(t *testing.T, c *astrald.Client, ctxID *astral.Identity) {
	t.Helper()
	ctx := astral.NewContext(nil).WithIdentity(ctxID)
	q := astral.Launch(astral.NewQuery(ctxID, nil, "test"))
	if _, err := c.RouteQuery(ctx, q); err != nil {
		t.Fatalf("RouteQuery: %v", err)
	}
}

func TestNewClientAsReportsGuestAndHost(t *testing.T) {
	node := &idRecordingNode{id: newTestIdentity()}
	guest := newTestIdentity()

	c := NewClientAs(node, guest)

	if !c.GuestID().IsEqual(guest) {
		t.Fatalf("GuestID() = %v, want %v", c.GuestID(), guest)
	}
	if !c.HostID().IsEqual(node.id) {
		t.Fatalf("HostID() = %v, want the node identity %v", c.HostID(), node.id)
	}
}

func TestNewNodeClientActsAsTheNode(t *testing.T) {
	node := &idRecordingNode{id: newTestIdentity()}

	c := NewNodeClient(node)

	if !c.GuestID().IsEqual(node.id) || !c.HostID().IsEqual(node.id) {
		t.Fatalf("NewNodeClient guest/host = %v/%v, want both %v", c.GuestID(), c.HostID(), node.id)
	}
}

func TestRouterAdapterRoutesAsHostWhenGuestDiffers(t *testing.T) {
	node := &idRecordingNode{id: newTestIdentity()}
	guest := newTestIdentity()

	routeAdapterQuery(t, NewClientAs(node, guest), guest)

	if node.calls != 1 || !node.seen[0].IsEqual(node.id) {
		t.Fatalf("router saw context identities %v (%d calls), want one call as the host %v", node.seen, node.calls, node.id)
	}
}

func TestRouterAdapterKeepsContextIdentityForHostGuest(t *testing.T) {
	node := &idRecordingNode{id: newTestIdentity()}
	other := newTestIdentity()

	routeAdapterQuery(t, NewClientAs(node, node.id), other)

	if node.calls != 1 || !node.seen[0].IsEqual(other) {
		t.Fatalf("router saw context identities %v (%d calls), want one call as %v", node.seen, node.calls, other)
	}
}

func TestRouterAdapterKeepsContextIdentityForNilGuest(t *testing.T) {
	node := &idRecordingNode{id: newTestIdentity()}
	other := newTestIdentity()

	routeAdapterQuery(t, NewClientAs(node, nil), other)

	if node.calls != 1 || !node.seen[0].IsEqual(other) {
		t.Fatalf("router saw context identities %v (%d calls), want one call as %v", node.seen, node.calls, other)
	}
}

func TestRouterAdapterReturnsRouterError(t *testing.T) {
	wantErr := errors.New("route failed")
	node := &idRecordingNode{id: newTestIdentity(), err: wantErr}
	c := NewNodeClient(node)

	ctx := astral.NewContext(nil).WithIdentity(node.id)
	q := astral.Launch(astral.NewQuery(node.id, nil, "test"))
	conn, err := c.RouteQuery(ctx, q)

	if err != wantErr || conn != nil {
		t.Fatalf("RouteQuery = (%v, %v), want (nil, %v)", conn, err, wantErr)
	}
}
