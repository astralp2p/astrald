package user

import (
	"testing"

	"github.com/astralp2p/astrald/mod/user/src/swarmstate"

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
		if _, err := f.files.Read(nil, swarmstate.Name(*id, sc)); err != nil {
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

	if err := f.mod.claim(f.mod.ctx, nil, signed); err != nil {
		t.Fatalf("claim: %v", err)
	}

	f.requireStored(t, signed)
}

// TestClaimAddsNoIndexedContract: the claim adds its own contracts alone. A
// Membership of the user and a hosted_app contract this node issued, both in
// the auth index before the claim, stay out of the store: a contract reaches
// SwarmState only through Add (c8_preclaim), and mod/apphost adds the
// hosted_app contracts of its apps (host_relays).
func TestClaimAddsNoIndexedContract(t *testing.T) {
	f := newUnclaimedStoreFixture(t)
	membership := nodeContract(f.userID, astral.GenerateIdentity())
	ownApp := hostedAppContract(f.nodeID, astral.GenerateIdentity())
	for _, sc := range []*auth.SignedContract{membership, ownApp} {
		f.auth.seed(sc)
	}

	claim := nodeContract(f.userID, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, nil, claim); err != nil {
		t.Fatalf("claim: %v", err)
	}

	f.requireStored(t, claim)
	f.requireNotStored(t, membership, ownApp)
}
