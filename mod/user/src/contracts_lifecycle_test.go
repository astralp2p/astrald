package user

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
)

// contractsLifecycleNearby is a nearby module that counts its Broadcast calls.
type contractsLifecycleNearby struct {
	nearbymod.Module
	broadcasts atomic.Int32
}

func (n *contractsLifecycleNearby) Broadcast() error {
	n.broadcasts.Add(1)
	return nil
}

// contractsLifecycleFixture is a receiverFixture on an unclaimed node whose
// nearby module counts broadcasts.
func contractsLifecycleFixture(t *testing.T) (*receiverFixture, *contractsLifecycleNearby) {
	t.Helper()
	f := newReceiverFixture(t, nil)
	f.userID = astral.GenerateIdentity()
	nearby := &contractsLifecycleNearby{}
	f.mod.Nearby = nearby
	return f, nearby
}

// TestOnActiveContractChanged_ClearsAContractForAnotherNode covers the scrub
// branch: a stored contract whose subject is another node never stays active
// and is never indexed.
func TestOnActiveContractChanged_ClearsAContractForAnotherNode(t *testing.T) {
	f, nearby := contractsLifecycleFixture(t)
	signed := nodeContract(f.userID, astral.GenerateIdentity())
	if err := f.mod.config.ActiveContract.Set(nil, signed); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	f.mod.onActiveContractChanged(signed)

	if ac := f.mod.ActiveContract(); ac != nil {
		t.Errorf("ActiveContract() = %v; want nil after the scrub", ac)
	}
	if n := len(f.auth.received()); n != 0 {
		t.Errorf("indexed %d contracts; want none", n)
	}
	if n := nearby.broadcasts.Load(); n != 0 {
		t.Errorf("Broadcast called %d times; want none", n)
	}
	if f.mod.WasOwned() {
		t.Error("WasOwned() = true after an invalid contract; want false")
	}
}

// TestOnActiveContractChanged_ActivatesAValidContract covers the activation
// branch: a valid contract for this node is indexed, announced once nearby and
// recorded in the ownership history.
func TestOnActiveContractChanged_ActivatesAValidContract(t *testing.T) {
	f, nearby := contractsLifecycleFixture(t)
	signed := nodeContract(f.userID, f.nodeID)
	if err := f.mod.config.ActiveContract.Set(nil, signed); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	f.mod.onActiveContractChanged(signed)

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Errorf("indexed %v; want the active contract alone", got)
	}
	if n := nearby.broadcasts.Load(); n != 1 {
		t.Errorf("Broadcast called %d times; want 1", n)
	}
	if !f.mod.WasOwned() {
		t.Error("WasOwned() = false after activation; want true")
	}
	if ac := f.mod.ActiveContract(); ac != signed {
		t.Errorf("ActiveContract() = %v; want the activated contract", ac)
	}
}

// TestSwarmPeers_ExcludesTheLocalNode covers SwarmPeers: the local swarm minus
// this node.
func TestSwarmPeers_ExcludesTheLocalNode(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.auth.seed(nodeContract(userID, f.nodeID))
	a := f.addSibling()
	b := f.addSibling()

	peers := f.mod.SwarmPeers()

	if len(peers) != 2 || !slicesContainsIdentity(peers, a) || !slicesContainsIdentity(peers, b) {
		t.Fatalf("SwarmPeers() = %v; want [%v %v]", peers, a, b)
	}
}

// TestIssueMembership_WithoutActiveContract covers the unclaimed guard: an
// unclaimed node issues nothing.
func TestIssueMembership_WithoutActiveContract(t *testing.T) {
	f := newReceiverFixture(t, nil)

	// note: nil ctx is safe; the guard returns before ctx is read.
	signed, err := f.mod.IssueMembership(nil, astral.GenerateIdentity())

	if !errors.Is(err, user.ErrNoActiveContract) {
		t.Errorf("IssueMembership err = %v; want %v", err, user.ErrNoActiveContract)
	}
	if signed != nil {
		t.Errorf("IssueMembership returned %v; want nil", signed)
	}
}

// TestWasOwned_FreshModule covers the empty ownership history.
func TestWasOwned_FreshModule(t *testing.T) {
	mod := &Module{}

	if mod.WasOwned() {
		t.Fatal("WasOwned() = true on a fresh module; want false")
	}
}

// TestRecordOwnership_IsIdempotent covers both recordOwnership branches: the
// first call records the history and the second call keeps it.
func TestRecordOwnership_IsIdempotent(t *testing.T) {
	f := newReceiverFixture(t, nil)

	f.mod.recordOwnership()
	f.mod.recordOwnership()

	if !f.mod.WasOwned() {
		t.Error("WasOwned() = false after recordOwnership; want true")
	}
	owned := f.mod.config.Owned.Get()
	if owned == nil || !bool(*owned) {
		t.Errorf("Owned = %v; want true", owned)
	}
}
