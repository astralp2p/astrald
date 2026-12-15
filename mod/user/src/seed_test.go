package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// membershipContract is the Membership issuer gives subject, answering no
// request, that expires after validity; a negative validity gives one that
// has already expired. An error fails t as a broken fixture.
func membershipContract(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.Contract {
	t.Helper()

	// why: user.NewMembership refuses a validity that is not positive, and an
	// expired row needs one.
	c := membershipOf(t, issuer, subject, time.Hour)
	c.ExpiresAt = astral.Time(time.Now().Add(validity))
	return c
}

// powerContract is the management contract by which issuer gives subject
// action, a management permit (Holds), that expires after validity; a
// negative validity gives one that has already expired. An error fails t as a
// broken fixture.
func powerContract(t testing.TB, issuer, subject *astral.Identity, action string, validity time.Duration) *auth.Contract {
	t.Helper()

	c, err := user.NewManagementContract(issuer, subject, action, astral.Time(time.Now().Add(validity)))
	if err != nil {
		t.Fatalf("seed power: %v", err)
	}
	return c
}

// managesSwarm is the powers of a ManageSwarmAction holder, for the fixtures
// that take the management permits of a member; nil is a Member without any.
var managesSwarm = []string{manageSwarmAction}

// seedContract adds sc to the SwarmState of mod, then indexes it through the
// auth module of mod, as a contract that enters through SwarmState is.
//
// why both: the readers of the members and the powers read the set, and the
// auth walk reads the index, so a fixture holds the contract where each looks.
// note: the store of a fixture that seeds through it admits every entry and
// runs no hook (bareStore, readModule).
func seedContract(t *testing.T, mod *Module, sc *auth.SignedContract) {
	t.Helper()
	ctx := astral.NewContext(nil)
	if _, err := mod.swarmState.Add(ctx, sc); err != nil {
		t.Fatalf("add the contract to SwarmState: %v", err)
	}
	if err := mod.Auth.IndexContract(ctx, sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

// seedMembership seeds (seedContract) the Membership issuer gives subject that
// expires after validity, signed unchecked (signedUnchecked).
func seedMembership(t *testing.T, mod *Module, issuer, subject *astral.Identity, validity time.Duration) {
	t.Helper()
	seedContract(t, mod, signedUnchecked(membershipContract(t, issuer, subject, validity)))
}

// seedPower seeds (seedContract) the contract by which issuer gives subject
// action, a management permit, that expires after validity, signed unchecked
// (signedUnchecked). The power counts only while subject also holds a
// Membership in force (seedMembership).
func seedPower(t *testing.T, mod *Module, issuer, subject *astral.Identity, action string, validity time.Duration) {
	t.Helper()
	seedContract(t, mod, signedUnchecked(powerContract(t, issuer, subject, action, validity)))
}

// seedMember seeds a Membership issuer gives subject and a contract of each
// of powers, all expiring after validity: a Member without powers, a
// ManageSwarmAction holder, a ManageUserDataAction holder, or both.
func seedMember(t *testing.T, mod *Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	seedMembership(t, mod, issuer, subject, validity)
	for _, action := range powers {
		seedPower(t, mod, issuer, subject, action, validity)
	}
}

// holdContracts makes contracts the auth index of mod, a fixed set
// (adminNetworkContracts), and adds each to the SwarmState of mod, which
// admits every entry and runs no hook (bareStore).
//
// why both: as in seedContract.
func holdContracts(t *testing.T, mod *Module, contracts ...*auth.SignedContract) {
	t.Helper()
	mod.Deps.Auth = &adminNetworkContracts{contracts: contracts}
	for _, sc := range contracts {
		if _, err := mod.swarmState.Add(astral.NewContext(nil), sc); err != nil {
			t.Fatalf("add the contract to SwarmState: %v", err)
		}
	}
}
