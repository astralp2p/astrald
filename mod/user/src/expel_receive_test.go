package user

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// expelReceiveNodes records CloseLinks calls and fails them for failFor.
type expelReceiveNodes struct {
	nodesmod.Module
	failFor *astral.Identity
	closed  []*astral.Identity
}

func (n *expelReceiveNodes) CloseLinks(id *astral.Identity) error {
	n.closed = append(n.closed, id)
	if id.IsEqual(n.failFor) {
		return errors.New("close links failed")
	}
	return nil
}

// expelReceiveSibling registers id as a sibling of mod and returns a pointer
// that reports whether its link task was cancelled.
func expelReceiveSibling(mod *Module, id *astral.Identity) *bool {
	cancelled := new(bool)
	mod.addSibling(id, func() { *cancelled = true }, func() {})
	return cancelled
}

// TestReceiveExpulsion_RejectsANilBan covers the nil guard: an absent ban or a
// ban without its expulsion is refused.
func TestReceiveExpulsion_RejectsANilBan(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())

	for _, signed := range []*user.SignedExpulsion{nil, {}} {
		if err := f.mod.receiveExpulsion(signed); !errors.Is(err, objectsmod.ErrPushRejected) {
			t.Errorf("receiveExpulsion(%v) = %v; want %v", signed, err, objectsmod.ErrPushRejected)
		}
	}
}

// TestReceiveExpulsion_RejectsAnUnsignedBanFromTheActiveIssuer covers the
// verification branch: a ban from the active issuer without the issuer
// signature is refused, stored nowhere and enforced on nobody.
func TestReceiveExpulsion_RejectsAnUnsignedBanFromTheActiveIssuer(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	subject := f.addSibling()
	signed := sampleSigned(userID, subject)
	signed.IssuerSig = nil

	err := f.mod.receiveExpulsion(signed)

	if !errors.Is(err, objectsmod.ErrPushRejected) {
		t.Errorf("receiveExpulsion = %v; want %v", err, objectsmod.ErrPushRejected)
	}
	stored, err := f.mod.db.ExpelledSubjects(userID)
	if err != nil {
		t.Fatalf("ExpelledSubjects: %v", err)
	}
	if len(stored) != 0 {
		t.Errorf("stored bans on %v; want none", stored)
	}
	select {
	case id := <-f.nodes.closed:
		t.Errorf("closed links to %v; want none", id)
	default:
	}
	if f.mod.ActiveContract() == nil {
		t.Error("the active contract was cleared; want it kept")
	}
}

// TestVerifyExpulsion_MissingIssuerSignature covers the signature presence check.
func TestVerifyExpulsion_MissingIssuerSignature(t *testing.T) {
	f := newReceiverFixture(t, nil)
	signed := sampleSigned(astral.GenerateIdentity(), astral.GenerateIdentity())
	signed.IssuerSig = nil

	err := f.mod.verifyExpulsion(signed)

	if err == nil || err.Error() != "missing issuer signature" {
		t.Fatalf("verifyExpulsion = %v; want missing issuer signature", err)
	}
}

// TestApplyExpulsion_OfTheLocalNodeLeavesTheSwarm covers the self branch: a ban
// on this node clears its active contract.
func TestApplyExpulsion_OfTheLocalNodeLeavesTheSwarm(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())

	f.mod.applyExpulsion(f.nodeID)

	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("ActiveContract() = %v; want nil", ac)
	}
}

// TestLeaveSwarm_StopsEverySibling covers leaveSwarm: every sibling task is
// cancelled and unregistered, every sibling link is closed, and the active
// contract is cleared.
func TestLeaveSwarm_StopsEverySibling(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	cancelledA := expelReceiveSibling(f.mod, a)
	cancelledB := expelReceiveSibling(f.mod, b)

	f.mod.leaveSwarm()

	if !*cancelledA || !*cancelledB {
		t.Errorf("cancelled A %v, B %v; want both", *cancelledA, *cancelledB)
	}
	var closed []*astral.Identity
	for len(closed) < 2 {
		select {
		case id := <-f.nodes.closed:
			closed = append(closed, id)
		default:
			t.Fatalf("closed links to %v; want A and B", closed)
		}
	}
	if !slicesContainsIdentity(closed, a) || !slicesContainsIdentity(closed, b) {
		t.Errorf("closed links to %v; want A %v and B %v", closed, a, b)
	}
	if n := len(f.mod.sibs.Values()); n != 0 {
		t.Errorf("%d siblings registered; want none", n)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Errorf("ActiveContract() = %v; want nil", ac)
	}
}

// TestLeaveSwarm_ContinuesPastACloseLinksError covers the CloseLinks error
// branch: a failed close of one sibling neither stops the close of the other
// nor keeps the active contract.
func TestLeaveSwarm_ContinuesPastACloseLinksError(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	nodes := &expelReceiveNodes{failFor: a}
	f.mod.Nodes = nodes
	expelReceiveSibling(f.mod, a)
	cancelledB := expelReceiveSibling(f.mod, b)

	f.mod.leaveSwarm()

	if !slicesContainsIdentity(nodes.closed, b) {
		t.Errorf("closed links to %v; want B %v among them", nodes.closed, b)
	}
	if !*cancelledB {
		t.Error("B's link task was not cancelled")
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Errorf("ActiveContract() = %v; want nil", ac)
	}
}
