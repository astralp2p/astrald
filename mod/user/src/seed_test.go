package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// membershipContract is the Membership issuer gives subject, answering no
// request, that expires after validity; a negative validity gives one that
// has already expired. An error fails t as a broken fixture.
func membershipContract(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.Contract {
	t.Helper()

	// why: user.NewMembership refuses a validity that is not positive, and an
	// expired row needs one.
	c := membershipOf(t, issuer, subject, user.TierMember, time.Hour)
	c.ExpiresAt = astral.Time(time.Now().Add(validity))
	return c
}

// powerContract is the contract by which issuer gives subject action, a
// management permit (Holds), that expires after validity; a negative
// validity gives one that has already expired. An error fails t as a broken
// fixture.
//
// todo: a membership at the tier Holds reads for action until astral-go has
// the management contracts (next bump): Privileged for ManageSwarmAction,
// Trusted for ManageUserDataAction.
func powerContract(t testing.TB, issuer, subject *astral.Identity, action string, validity time.Duration) *auth.Contract {
	t.Helper()

	tier, ok := map[string]user.Tier{
		manageSwarmAction:    user.TierPrivileged,
		manageUserDataAction: user.TierTrusted,
	}[action]
	if !ok {
		t.Fatalf("seed power: %q is no management permit", action)
	}
	c := membershipOf(t, issuer, subject, tier, time.Hour)
	c.ExpiresAt = astral.Time(time.Now().Add(validity))
	return c
}

// managesSwarm is the powers of a ManageSwarmAction holder, for the fixtures
// that take the management permits of a member; nil is a Member without any.
var managesSwarm = []string{manageSwarmAction}

// seedMembership indexes the Membership issuer gives subject that expires
// after validity, unchecked (indexUnchecked).
func seedMembership(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration) {
	t.Helper()
	indexUnchecked(t, authority, membershipContract(t, issuer, subject, validity))
}

// seedPower indexes the contract by which issuer gives subject action, a
// management permit, that expires after validity, unchecked
// (indexUnchecked). Once Holds reads the management contracts, the power
// counts only while subject also holds a Membership in force
// (seedMembership).
func seedPower(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, action string, validity time.Duration) {
	t.Helper()
	indexUnchecked(t, authority, powerContract(t, issuer, subject, action, validity))
}

// seedMember indexes a Membership issuer gives subject and a contract of
// each of powers, all expiring after validity: a Member without powers, a
// ManageSwarmAction holder, a ManageUserDataAction holder, or both.
func seedMember(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	seedMembership(t, authority, issuer, subject, validity)
	for _, action := range powers {
		seedPower(t, authority, issuer, subject, action, validity)
	}
}
