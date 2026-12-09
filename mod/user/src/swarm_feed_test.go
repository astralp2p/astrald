package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// newUnclaimedStoreFixture is a storeFixture of an unclaimed node that can
// claim: its objects module stores in memory.
func newUnclaimedStoreFixture(t *testing.T) *storeFixture {
	t.Helper()
	f := newStoreFixture(t, false)
	f.userID = astral.GenerateIdentity()
	f.mod.Objects = &memObjects{}
	return f
}

// requireStored fails unless the store and its files hold each contract.
func (f *storeFixture) requireStored(t *testing.T, contracts ...*auth.SignedContract) {
	t.Helper()
	for _, sc := range contracts {
		id := mustID(t, sc)
		if !f.mod.swarmState.Has(id) {
			t.Errorf("the store lacks the contract %v -> %v", sc.Issuer, sc.Subject)
		}
		if _, err := f.files.Read(nil, id.String()); err != nil {
			t.Errorf("the files lack the contract %v -> %v: %v", sc.Issuer, sc.Subject, err)
		}
	}
}

// requireNotStored fails when the store holds any of the contracts.
func (f *storeFixture) requireNotStored(t *testing.T, contracts ...*auth.SignedContract) {
	t.Helper()
	for _, sc := range contracts {
		if f.mod.swarmState.Has(mustID(t, sc)) {
			t.Errorf("the store holds the contract %v -> %v", sc.Issuer, sc.Subject)
		}
	}
}

// addActive adds the active contract of a claimed fixture to its store, as
// Run does, so the node is a member of the set.
func (f *storeFixture) addActive(t *testing.T) {
	t.Helper()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, f.mod.ActiveContract()); err != nil {
		t.Fatalf("add the active contract: %v", err)
	}
}

func TestClaimAddsMembershipToStore(t *testing.T) {
	f := newUnclaimedStoreFixture(t)
	signed := nodeContract(f.userID, f.nodeID)

	if err := f.mod.claim(f.mod.ctx, signed); err != nil {
		t.Fatalf("claim: %v", err)
	}

	f.requireStored(t, signed)
}

func TestPushedMembershipAddsToStore(t *testing.T) {
	f := newStoreFixture(t, true)
	sender := f.addSibling()
	f.addActive(t)
	pushed := nodeContract(f.userID, astral.GenerateIdentity())

	if err := f.mod.receiveSignedContract(sender, pushed); err != nil {
		t.Fatalf("receive: %v", err)
	}

	f.requireStored(t, pushed)
}

func TestRelayForIndexedForThisNodeIsMirrored(t *testing.T) {
	f := newStoreFixture(t, true)
	f.addActive(t)
	relay := relayForContract(astral.GenerateIdentity(), f.nodeID)

	f.mod.onContractIndexed(relay)

	f.requireStored(t, relay)
}

// TestRelayForOfAnotherHostIsNotMirrored checks that the mirror leaves out the
// relay-for contract of another member's app, which the store would admit.
func TestRelayForOfAnotherHostIsNotMirrored(t *testing.T) {
	f := newStoreFixture(t, true)
	f.addActive(t)
	member := astral.GenerateIdentity()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, member)); err != nil {
		t.Fatalf("add the membership of the host: %v", err)
	}
	relay := relayForContract(astral.GenerateIdentity(), member)

	f.mod.onContractIndexed(relay)

	f.requireNotStored(t, relay)
	if _, err := f.mod.swarmState.Add(f.mod.ctx, relay); err != nil {
		t.Errorf("the store refuses the contract the mirror left out: %v", err)
	}
}

// TestBackfillAddsExistingContractsAtClaim covers an app registered before a
// claim: the unclaimed store admits nothing, and the claim adds every indexed
// membership of the user and every relay-for contract of a member host.
func TestBackfillAddsExistingContractsAtClaim(t *testing.T) {
	f := newUnclaimedStoreFixture(t)
	member, stranger := astral.GenerateIdentity(), astral.GenerateIdentity()
	ownApp := relayForContract(astral.GenerateIdentity(), f.nodeID)
	membership := nodeContract(f.userID, member)
	memberApp := relayForContract(astral.GenerateIdentity(), member)
	strangerApp := relayForContract(astral.GenerateIdentity(), stranger)
	// note: seeded in an order that puts each relay-for ahead of its anchor.
	for _, sc := range []*auth.SignedContract{ownApp, memberApp, strangerApp, membership} {
		f.auth.seed(sc)
	}
	f.mod.onContractIndexed(ownApp)
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("Head before the claim = %v, want 0", head)
	}

	claim := nodeContract(f.userID, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, claim); err != nil {
		t.Fatalf("claim: %v", err)
	}

	f.requireStored(t, claim, membership, ownApp, memberApp)
	f.requireNotStored(t, strangerApp)
}

// TestMirrorLoopTerminates checks that an entry the store indexes, and a
// contract the index mirrors into the store, each end after one round.
func TestMirrorLoopTerminates(t *testing.T) {
	f := newStoreFixture(t, true)
	f.auth.onIndexed = f.mod.onContractIndexed
	f.addActive(t)
	storeFirst := relayForContract(astral.GenerateIdentity(), f.nodeID)
	indexFirst := relayForContract(astral.GenerateIdentity(), f.nodeID)

	done := make(chan error, 1)
	go func() {
		_, err := f.mod.swarmState.Add(f.mod.ctx, storeFirst)
		if err == nil {
			err = f.auth.IndexContract(f.mod.ctx, indexFirst)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("add: %v", err)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the store and the mirror did not end")
	}

	f.requireStored(t, storeFirst, indexFirst)
	if n := f.files.count(); n != 3 {
		t.Errorf("the files hold %v entries, want 3", n)
	}
	if got := f.indexedIDs(t); len(got) != 3 {
		t.Errorf("auth index received %v, want each of the 3 entries once", got)
	}
}
