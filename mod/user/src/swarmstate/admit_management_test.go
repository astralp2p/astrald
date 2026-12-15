package swarmstate

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// management returns the management contract of action that issuer gives
// subject, expiring at until.
func management(t *testing.T, issuer, subject key, action string, until time.Time) *auth.SignedContract {
	t.Helper()
	c, err := user.NewManagementContract(issuer.id, subject.id, action, astral.Time(until))
	if err != nil {
		t.Fatal(err)
	}
	return signContract(t, c, issuer, subject)
}

// withPermits returns a contract from issuer to subject that carries a
// permit for each action, expiring at until.
func withPermits(t *testing.T, issuer, subject key, until time.Time, actions ...string) *auth.SignedContract {
	t.Helper()
	c := &auth.Contract{Issuer: issuer.id, Subject: subject.id, ExpiresAt: astral.Time(until)}
	for _, action := range actions {
		c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(action)})
	}
	return signContract(t, c, issuer, subject)
}

// managementStore returns a store that admits by AdmitAnchored for the user u.
func managementStore(u key) *Store {
	return New(newMemFiles(), testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
}

// TestManagementNeedsSubjectMembership: a management contract of the user
// waits for a Membership of its subject, and enters once one arrives.
func TestManagementNeedsSubjectMembership(t *testing.T) {
	u, m := newKey(), newKey()
	s := managementStore(u)
	ctx := astral.NewContext(nil)
	sc := management(t, u, m, manageSwarmAction, time.Now().Add(30*time.Minute))

	if _, err := s.Add(ctx, sc); !errors.Is(err, ErrNotYet) {
		t.Fatalf("Add before the Membership: %v, want ErrNotYet", err)
	}
	if _, err := s.Add(ctx, membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	id, err := s.Add(ctx, sc)
	if err != nil {
		t.Fatalf("Add after the Membership: %v", err)
	}
	if !s.Has(id) {
		t.Error("the management contract is not in the set")
	}
}

// TestManagementLaterThanMembershipNotAdmitted: a management contract that
// outlasts every Membership of its subject waits, and the set never holds it
// until a Membership that lasts as long arrives.
func TestManagementLaterThanMembershipNotAdmitted(t *testing.T) {
	u, m := newKey(), newKey()
	s := managementStore(u)
	ctx := astral.NewContext(nil)
	until := time.Now().Add(2 * time.Hour)
	sc := management(t, u, m, manageUserDataAction, until)

	if _, err := s.Add(ctx, membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, sc); !errors.Is(err, ErrNotYet) {
		t.Fatalf("Add over an hour's Membership: %v, want ErrNotYet", err)
	}
	if s.Has(mustID(t, sc)) {
		t.Fatal("the set holds a management contract longer than the Membership")
	}

	if _, err := s.Add(ctx, contract(t, u, m, memberAction, until)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, sc); err != nil {
		t.Fatalf("Add once a Membership lasts as long: %v", err)
	}
}

// TestManagementOnlyFromTheUser: a management contract that the user did not
// issue never enters the set, whether a member, a holder of ManageSwarmAction
// or a stranger issued it, and neither does one to the user.
func TestManagementOnlyFromTheUser(t *testing.T) {
	u, h, m, stranger := newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	set := setOf(t, membership(t, u, h), membership(t, u, m), management(t, u, h, manageSwarmAction, until))
	admit := AdmitAnchored(testKinds(), u.id, verifySig)

	for name, sc := range map[string]*auth.SignedContract{
		"holder to a member": management(t, h, m, manageUserDataAction, until),
		"member to a member": management(t, m, h, manageSwarmAction, until),
		"stranger":           management(t, stranger, m, manageUserDataAction, until),
		"user to user":       management(t, u, u, manageSwarmAction, until),
		"holder to the user": management(t, h, u, manageUserDataAction, until),
	} {
		if got := admit(set, sc); got != Reject {
			t.Errorf("%v: verdict %v, want Reject", name, got)
		}
	}
}

// TestManagementWithExtraPermitRejected: a contract that names a management
// permit beside another permit, or with a delegation, is no management
// contract and never enters the set.
func TestManagementWithExtraPermitRejected(t *testing.T) {
	u, m := newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	set := setOf(t, membership(t, u, m))
	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	delegable := withPermits(t, u, m, until, manageSwarmAction)
	delegable.Permits[0].Delegation = 1

	for name, sc := range map[string]*auth.SignedContract{
		"two management permits": withPermits(t, u, m, until, manageSwarmAction, manageUserDataAction),
		"and another permit":     withPermits(t, u, m, until, manageUserDataAction, otherAction),
		"delegable":              signContract(t, delegable.Contract, u, m),
	} {
		if got := admit(set, sc); got != Reject {
			t.Errorf("%v: verdict %v, want Reject", name, got)
		}
	}
}

// TestMembershipWithExtraPermitRejected: a contract that names the member
// permit beside any other permit is no Membership and never enters the set,
// whoever issued it.
func TestMembershipWithExtraPermitRejected(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	set := setOf(t, membership(t, u, m))
	admit := AdmitAnchored(testKinds(), u.id, verifySig)

	for name, sc := range map[string]*auth.SignedContract{
		"user, member and management": withPermits(t, u, x, until, memberAction, manageSwarmAction),
		"user, member and other":      withPermits(t, u, x, until, memberAction, otherAction),
		"member, member and other":    withPermits(t, m, x, until, otherAction, memberAction),
	} {
		if got := admit(set, sc); got != Reject {
			t.Errorf("%v: verdict %v, want Reject", name, got)
		}
	}
}
