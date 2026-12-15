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

// TestManagementFromHolder: a member that holds a ManageSwarmAction contract
// in the set may issue a management contract that lasts no longer than it.
// One that lasts longer, or an issuer that holds only ManageUserDataAction,
// waits.
func TestManagementFromHolder(t *testing.T) {
	u, h, m := newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	members := []astral.Object{membership(t, u, h), membership(t, u, m)}

	tests := []struct {
		name  string
		power *auth.SignedContract
		entry *auth.SignedContract
		want  Verdict
	}{
		{"HolderIssuesAsLong", management(t, u, h, manageSwarmAction, until),
			management(t, h, m, manageUserDataAction, until), Accept},
		{"HolderIssuesManageSwarm", management(t, u, h, manageSwarmAction, until),
			management(t, h, m, manageSwarmAction, until.Add(-time.Minute)), Accept},
		{"HolderIssuesLonger", management(t, u, h, manageSwarmAction, until),
			management(t, h, m, manageUserDataAction, until.Add(time.Minute)), NotYet},
		{"IssuerHoldsOnlyManageUserData", management(t, u, h, manageUserDataAction, until),
			management(t, h, m, manageUserDataAction, until), NotYet},
	}
	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := setOf(t, append(members, tt.power)...)
			if got := admit(set, tt.entry); got != tt.want {
				t.Errorf("verdict %v, want %v", got, tt.want)
			}
		})
	}
}

// TestManagementFromNonHolderNotAdmitted: a management contract issued by a
// member without ManageSwarmAction, or by a stranger, never enters the set.
func TestManagementFromNonHolderNotAdmitted(t *testing.T) {
	u, m, x, stranger := newKey(), newKey(), newKey(), newKey()
	s := managementStore(u)
	ctx := astral.NewContext(nil)
	until := time.Now().Add(30 * time.Minute)
	for _, obj := range []astral.Object{membership(t, u, m), membership(t, u, x)} {
		if _, err := s.Add(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}

	for name, sc := range map[string]*auth.SignedContract{
		"member":   management(t, m, x, manageSwarmAction, until),
		"stranger": management(t, stranger, x, manageUserDataAction, until),
	} {
		if _, err := s.Add(ctx, sc); !errors.Is(err, ErrNotYet) {
			t.Errorf("Add of the contract of a %v: %v, want ErrNotYet", name, err)
		}
		if s.Has(mustID(t, sc)) {
			t.Errorf("the set holds the management contract of a %v", name)
		}
	}
}

// TestManagementToUserOrIssuerRejected: a management contract to the user or
// to its own issuer can never enter the set.
func TestManagementToUserOrIssuerRejected(t *testing.T) {
	u, h := newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	set := setOf(t, membership(t, u, h), management(t, u, h, manageSwarmAction, until))
	admit := AdmitAnchored(testKinds(), u.id, verifySig)

	for name, sc := range map[string]*auth.SignedContract{
		"user to user":       management(t, u, u, manageSwarmAction, until),
		"holder to the user": management(t, h, u, manageUserDataAction, until),
		"holder to itself":   management(t, h, h, manageUserDataAction, until),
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

// TestMembershipsListsOnlyUserIssued: Memberships lists every Membership the
// user issued to the identity in insertion order, expired ones included, and
// no Membership of an issuer that holds no ManageSwarmAction and no other
// contract.
func TestMembershipsListsOnlyUserIssued(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	first, expired := membership(t, u, m), contract(t, u, m, memberAction, time.Now().Add(-time.Hour))
	set := setOf(t,
		first,
		// note: setOf admits any entry; AdmitAnchored rejects the next one.
		membership(t, x, m),
		management(t, u, m, manageSwarmAction, until),
		membership(t, u, x),
		expired,
	)

	got := Memberships(set, u.id, m.id)
	if len(got) != 2 || *mustID(t, got[0]) != *mustID(t, first) || *mustID(t, got[1]) != *mustID(t, expired) {
		t.Errorf("Memberships = %v, want the first and the expired Membership of m", got)
	}
	if got := Memberships(set, u.id, newKey().id); len(got) != 0 {
		t.Errorf("Memberships of an unknown identity = %v, want none", got)
	}
}
