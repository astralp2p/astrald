package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// TestHoldsUserIssued: a member holds each management permit the user issued
// it a contract of, and no other.
func TestHoldsUserIssued(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarmManager, dataManager, both := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, both, time.Hour, user.ManagementActions...)

	for _, c := range []struct {
		name   string
		id     *astral.Identity
		action string
		want   bool
	}{
		{"a ManageSwarmAction holder, ManageSwarmAction", swarmManager, manageSwarmAction, true},
		{"a ManageSwarmAction holder, ManageUserDataAction", swarmManager, manageUserDataAction, false},
		{"a ManageUserDataAction holder, ManageUserDataAction", dataManager, manageUserDataAction, true},
		{"a ManageUserDataAction holder, ManageSwarmAction", dataManager, manageSwarmAction, false},
		{"a holder of both, ManageSwarmAction", both, manageSwarmAction, true},
		{"a holder of both, ManageUserDataAction", both, manageUserDataAction, true},
		{"the user", userID, manageSwarmAction, false},
		{"no identity", nil, manageSwarmAction, false},
	} {
		if got := mod.Holds(c.id, c.action); got != c.want {
			t.Errorf("%s: Holds = %v; want %v", c.name, got, c.want)
		}
	}
}

// TestHoldsRequiresMembershipInForce: a management contract gives nothing to
// a node without a Membership, or whose Membership expired, and nothing on an
// unclaimed node.
func TestHoldsRequiresMembershipInForce(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	outsider, lapsed := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedPower(t, authority, userID, outsider, manageSwarmAction, time.Hour)
	seedMembership(t, authority, userID, lapsed, -time.Minute)
	seedPower(t, authority, userID, lapsed, manageSwarmAction, time.Hour)

	if mod.Holds(outsider, manageSwarmAction) {
		t.Error("a node without a Membership holds ManageSwarmAction")
	}
	if mod.Holds(lapsed, manageSwarmAction) {
		t.Error("a node whose Membership expired holds ManageSwarmAction")
	}

	member := astral.GenerateIdentity()
	seedMember(t, authority, userID, member, time.Hour, manageSwarmAction)
	if err := mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatal(err)
	}
	if mod.Holds(member, manageSwarmAction) {
		t.Error("a holder holds ManageSwarmAction on an unclaimed node")
	}
}

// TestHoldsRefusesExpelledHolderAndIssuer: an expelled member holds nothing,
// and a contract that neither the user nor a member issued gives nothing.
func TestHoldsRefusesExpelledHolderAndIssuer(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	expelled, granted := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, granted, time.Hour)
	seedPower(t, authority, astral.GenerateIdentity(), granted, manageSwarmAction, time.Hour)
	seedBans(t, mod, sampleSigned(userID, expelled))

	if mod.Holds(expelled, manageSwarmAction) {
		t.Error("an expelled member holds ManageSwarmAction")
	}
	if mod.Holds(granted, manageSwarmAction) {
		t.Error("a contract of an outsider gives ManageSwarmAction")
	}
}

// TestHoldsEndsAtExpiry: a power lasts until the latest expiry among the
// management contracts of its action, and an expired one gives nothing.
func TestHoldsEndsAtExpiry(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	lapsed, renewed := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, authority, userID, lapsed, time.Hour)
	seedPower(t, authority, userID, lapsed, manageSwarmAction, -time.Minute)
	seedMember(t, authority, userID, renewed, 3*time.Hour)
	seedPower(t, authority, userID, renewed, manageSwarmAction, time.Hour)
	seedPower(t, authority, userID, renewed, manageSwarmAction, 2*time.Hour)

	if mod.Holds(lapsed, manageSwarmAction) {
		t.Error("an expired management contract gives ManageSwarmAction")
	}
	until := mod.heldUntil(renewed, manageSwarmAction).Time()
	if want := time.Now().Add(2 * time.Hour); until.Before(want.Add(-time.Minute)) || until.After(want) {
		t.Errorf("heldUntil = %v; want the later expiry, about %v", until, want)
	}
}

// TestHoldsIgnoresOtherAction: Holds answers only for a management permit; a
// contract of another action, the member permit included, or a contract with
// a second permit, holds nothing.
func TestHoldsIgnoresOtherAction(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	member := astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)
	indexPermit(t, authority, userID, member, auth.SudoAction{}.ObjectType(), 0)
	extra := powerContract(t, userID, member, manageUserDataAction, time.Hour)
	extra.Permits = append(extra.Permits, &auth.Permit{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())})
	indexUnchecked(t, authority, extra)

	for _, action := range []string{
		auth.SudoAction{}.ObjectType(), user.MemberAction{}.ObjectType(), "mod.test.unknown_action", manageUserDataAction,
	} {
		if mod.Holds(member, action) {
			t.Errorf("a member holds %v", action)
		}
	}
}

// TestManageSwarmUntil: the bound of this node's links is the latest expiry
// of its ManageSwarmAction contracts, and the zero time without one.
func TestManageSwarmUntil(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)

	if until := mod.manageSwarmUntil(); !until.Time().IsZero() {
		t.Fatalf("manageSwarmUntil without a power = %v; want the zero time", until)
	}

	seedMember(t, authority, userID, nodeID, 3*time.Hour, manageUserDataAction)
	seedPower(t, authority, userID, nodeID, manageSwarmAction, 2*time.Hour)
	until := mod.manageSwarmUntil().Time()
	if want := time.Now().Add(2 * time.Hour); until.Before(want.Add(-time.Minute)) || until.After(want) {
		t.Errorf("manageSwarmUntil = %v; want the expiry of the ManageSwarmAction contract, about %v", until, want)
	}
}
