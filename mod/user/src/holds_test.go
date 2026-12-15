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
// has already expired.
func membershipContract(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.Contract {
	t.Helper()

	// why: user.NewMembership refuses a validity that is not positive, and an
	// expired row needs one.
	c := membershipOf(t, issuer, subject, time.Hour)
	c.ExpiresAt = astral.Time(time.Now().Add(validity))
	return c
}

// powerContract is the management contract by which issuer gives subject
// action that expires after validity; a negative validity gives one that has
// already expired.
func powerContract(t testing.TB, issuer, subject *astral.Identity, action string, validity time.Duration) *auth.Contract {
	t.Helper()
	c, err := user.NewManagementContract(issuer, subject, action, astral.Time(time.Now().Add(validity)))
	if err != nil {
		t.Fatalf("new management contract: %v", err)
	}
	return c
}

// managesSwarm is the powers of a Privileged node, for the fixtures that take
// the powers of a member; nil is a Member.
var managesSwarm = []string{manageSwarmAction}

// seedMember indexes, unchecked (indexUnchecked), the Membership issuer gives
// subject and a management contract of each of powers, all expiring after
// validity.
func seedMember(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	indexUnchecked(t, authority, membershipContract(t, issuer, subject, validity))
	for _, action := range powers {
		indexUnchecked(t, authority, powerContract(t, issuer, subject, action, validity))
	}
}

// TestHolds: a member in force and not expelled holds each management permit
// the user issued it an in-force contract of, until the latest expiry among
// those contracts, and nothing else; an unclaimed node reads no power.
func TestHolds(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	id := astral.GenerateIdentity
	swarm, data, both, outsider, lapsed, expelled, foreign, expired, extra := id(), id(), id(), id(), id(), id(), id(), id(), id()
	seedMember(t, authority, userID, swarm, 3*time.Hour, manageSwarmAction)
	indexUnchecked(t, authority, powerContract(t, userID, swarm, manageSwarmAction, time.Hour))
	seedMember(t, authority, userID, data, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, both, time.Hour, user.ManagementActions...)
	indexUnchecked(t, authority, powerContract(t, userID, outsider, manageSwarmAction, time.Hour))
	seedMember(t, authority, userID, lapsed, -time.Minute)
	indexUnchecked(t, authority, powerContract(t, userID, lapsed, manageSwarmAction, time.Hour))
	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	seedBans(t, mod, sampleSigned(userID, expelled))
	seedMember(t, authority, userID, foreign, time.Hour)
	indexUnchecked(t, authority, powerContract(t, id(), foreign, manageSwarmAction, time.Hour))
	seedMember(t, authority, userID, expired, time.Hour)
	indexUnchecked(t, authority, powerContract(t, userID, expired, manageSwarmAction, -time.Minute))
	seedMember(t, authority, userID, extra, time.Hour)
	indexPermit(t, authority, userID, extra, auth.SudoAction{}.ObjectType(), 0)
	second := powerContract(t, userID, extra, manageUserDataAction, time.Hour)
	second.Permits = append(second.Permits, &auth.Permit{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())})
	indexUnchecked(t, authority, second)

	for _, c := range []struct {
		name   string
		id     *astral.Identity
		action string
		want   bool
	}{
		{"a ManageSwarmAction holder", swarm, manageSwarmAction, true},
		{"a ManageSwarmAction holder, ManageUserDataAction", swarm, manageUserDataAction, false},
		{"a ManageUserDataAction holder", data, manageUserDataAction, true},
		{"a ManageUserDataAction holder, ManageSwarmAction", data, manageSwarmAction, false},
		{"a holder of both, ManageSwarmAction", both, manageSwarmAction, true},
		{"a holder of both, ManageUserDataAction", both, manageUserDataAction, true},
		{"the user", userID, manageSwarmAction, false},
		{"no identity", nil, manageSwarmAction, false},
		{"a node without a Membership", outsider, manageSwarmAction, false},
		{"a node whose Membership expired", lapsed, manageSwarmAction, false},
		{"an expelled member", expelled, manageSwarmAction, false},
		{"a contract of another issuer", foreign, manageSwarmAction, false},
		{"an expired contract", expired, manageSwarmAction, false},
		{"a contract with a second permit", extra, manageUserDataAction, false},
		{"another action", extra, auth.SudoAction{}.ObjectType(), false},
		{"the member permit", swarm, user.MemberAction{}.ObjectType(), false},
		{"an unknown action", swarm, "mod.test.unknown_action", false},
	} {
		if got := mod.Holds(c.id, c.action); got != c.want {
			t.Errorf("%s: Holds = %v; want %v", c.name, got, c.want)
		}
	}

	until := mod.heldUntil(swarm, manageSwarmAction).Time()
	if want := time.Now().Add(3 * time.Hour); until.Before(want.Add(-time.Minute)) || until.After(want) {
		t.Errorf("heldUntil = %v; want the later expiry, about %v", until, want)
	}
	if until := mod.heldUntil(data, manageSwarmAction); !until.Time().IsZero() {
		t.Errorf("heldUntil without the power = %v; want the zero time", until)
	}

	if err := mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatal(err)
	}
	if mod.Holds(swarm, manageSwarmAction) {
		t.Error("a holder holds ManageSwarmAction on an unclaimed node")
	}
}
