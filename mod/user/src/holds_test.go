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
	_, mod := connectWalk(t, userID, nodeID)
	swarmManager, dataManager, both := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, mod, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, mod, userID, dataManager, time.Hour, manageUserDataAction)
	seedMember(t, mod, userID, both, time.Hour, user.ManagementActions...)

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
	_, mod := connectWalk(t, userID, nodeID)
	outsider, lapsed := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedPower(t, mod, userID, outsider, manageSwarmAction, time.Hour)
	seedMembership(t, mod, userID, lapsed, -time.Minute)
	seedPower(t, mod, userID, lapsed, manageSwarmAction, time.Hour)

	if mod.Holds(outsider, manageSwarmAction) {
		t.Error("a node without a Membership holds ManageSwarmAction")
	}
	if mod.Holds(lapsed, manageSwarmAction) {
		t.Error("a node whose Membership expired holds ManageSwarmAction")
	}

	member := astral.GenerateIdentity()
	seedMember(t, mod, userID, member, time.Hour, manageSwarmAction)
	if err := mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatal(err)
	}
	if mod.Holds(member, manageSwarmAction) {
		t.Error("a holder holds ManageSwarmAction on an unclaimed node")
	}
}

// TestHoldsRefusesExpelledHolderAndIssuer: an expelled member holds nothing,
// and a contract that neither the user nor a ManageSwarmAction holder issued
// gives nothing.
func TestHoldsRefusesExpelledHolderAndIssuer(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	expelled, granted := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, mod, userID, expelled, time.Hour, manageSwarmAction)
	seedMembership(t, mod, userID, granted, time.Hour)
	seedPower(t, mod, astral.GenerateIdentity(), granted, manageSwarmAction, time.Hour)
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
	_, mod := connectWalk(t, userID, nodeID)
	lapsed, renewed := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, mod, userID, lapsed, time.Hour)
	seedPower(t, mod, userID, lapsed, manageSwarmAction, -time.Minute)
	seedMember(t, mod, userID, renewed, 3*time.Hour)
	seedPower(t, mod, userID, renewed, manageSwarmAction, time.Hour)
	seedPower(t, mod, userID, renewed, manageSwarmAction, 2*time.Hour)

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
	seedMembership(t, mod, userID, member, time.Hour)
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
	_, mod := connectWalk(t, userID, nodeID)

	if until := mod.manageSwarmUntil(); !until.Time().IsZero() {
		t.Fatalf("manageSwarmUntil without a power = %v; want the zero time", until)
	}

	seedMember(t, mod, userID, nodeID, 3*time.Hour, manageUserDataAction)
	seedPower(t, mod, userID, nodeID, manageSwarmAction, 2*time.Hour)
	until := mod.manageSwarmUntil().Time()
	if want := time.Now().Add(2 * time.Hour); until.Before(want.Add(-time.Minute)) || until.After(want) {
		t.Errorf("manageSwarmUntil = %v; want the expiry of the ManageSwarmAction contract, about %v", until, want)
	}
}

// TestHoldsNodeIssuedWithinThreeLinks: a management contract that a
// ManageSwarmAction holder issued counts while at most swarmstate.MaxNodeLinks
// node-issued links stand between it and the user. user -> A -> B -> C -> T
// -> H: T holds through C, B and A; H, a fourth link away, does not.
func TestHoldsNodeIssuedWithinThreeLinks(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	a, b, c, tip, past := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(),
		astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, mod, userID, a, time.Hour, manageSwarmAction)
	issuer := a
	for _, subject := range []*astral.Identity{b, c, tip, past} {
		seedMembership(t, mod, userID, subject, time.Hour)
		seedPower(t, mod, issuer, subject, manageSwarmAction, time.Hour)
		issuer = subject
	}
	seedPower(t, mod, c, tip, manageUserDataAction, time.Hour)
	seedPower(t, mod, tip, past, manageUserDataAction, time.Hour)

	for _, row := range []struct {
		name   string
		id     *astral.Identity
		action string
		want   bool
	}{
		{"B, one node-issued link", b, manageSwarmAction, true},
		{"C, two node-issued links", c, manageSwarmAction, true},
		{"T, three node-issued links", tip, manageSwarmAction, true},
		{"T, ManageUserDataAction, three node-issued links", tip, manageUserDataAction, true},
		{"H, four node-issued links", past, manageSwarmAction, false},
		{"H, ManageUserDataAction, four node-issued links", past, manageUserDataAction, false},
	} {
		if got := mod.Holds(row.id, row.action); got != row.want {
			t.Errorf("%s: Holds = %v; want %v", row.name, got, row.want)
		}
	}
}

// TestHoldsVoidWhenIssuerLosesManageSwarm: what a node issued gives nothing
// once its issuer's ManageSwarmAction ends, by expiry or by expulsion, though
// the contract itself has not expired.
func TestHoldsVoidWhenIssuerLosesManageSwarm(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	lapsed, expelled, kept := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, mod, userID, lapsed, time.Hour)
	seedPower(t, mod, userID, lapsed, manageSwarmAction, -time.Minute)
	seedMember(t, mod, userID, expelled, time.Hour, manageSwarmAction)
	seedMember(t, mod, userID, kept, time.Hour, manageSwarmAction)

	fromLapsed, fromExpelled, fromKept := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, g := range []struct{ issuer, subject *astral.Identity }{
		{lapsed, fromLapsed}, {expelled, fromExpelled}, {kept, fromKept},
	} {
		seedMembership(t, mod, userID, g.subject, time.Hour)
		seedPower(t, mod, g.issuer, g.subject, manageSwarmAction, time.Hour)
		seedPower(t, mod, g.issuer, g.subject, manageUserDataAction, time.Hour)
	}
	seedBans(t, mod, sampleSigned(userID, expelled))

	for _, row := range []struct {
		name    string
		subject *astral.Identity
		want    bool
	}{
		{"issuer's ManageSwarmAction expired", fromLapsed, false},
		{"issuer expelled", fromExpelled, false},
		{"issuer still a holder", fromKept, true},
	} {
		for _, action := range user.ManagementActions {
			if got := mod.Holds(row.subject, action); got != row.want {
				t.Errorf("%s, %v: Holds = %v; want %v", row.name, action, got, row.want)
			}
		}
	}
}

// TestHoldsRefusesIssuerWithoutManageSwarm: a member that holds only
// ManageUserDataAction issues no power, of either action.
func TestHoldsRefusesIssuerWithoutManageSwarm(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	dataManager, granted := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, mod, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, mod, userID, granted, time.Hour)
	seedPower(t, mod, dataManager, granted, manageSwarmAction, time.Hour)
	seedPower(t, mod, dataManager, granted, manageUserDataAction, time.Hour)

	for _, action := range user.ManagementActions {
		if mod.Holds(granted, action) {
			t.Errorf("a contract of a ManageUserDataAction holder gives %v", action)
		}
	}
}

// TestHoldsCycleTerminates: two members that grant each other
// ManageSwarmAction, with no user-issued power between them, hold nothing,
// and the read ends.
func TestHoldsCycleTerminates(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, mod, userID, a, time.Hour)
	seedMembership(t, mod, userID, b, time.Hour)
	seedPower(t, mod, a, b, manageSwarmAction, time.Hour)
	seedPower(t, mod, b, a, manageSwarmAction, time.Hour)

	if mod.Holds(a, manageSwarmAction) || mod.Holds(b, manageSwarmAction) {
		t.Error("a cycle of node-issued grants holds ManageSwarmAction")
	}
}

// TestManageSwarmUntilBoundByIssuer: a ManageSwarmAction contract a holder
// issued to this node bounds this node's links by the end of the holder's
// own ManageSwarmAction, when that ends first.
func TestManageSwarmUntilBoundByIssuer(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	holder := astral.GenerateIdentity()
	seedMembership(t, mod, userID, holder, 3*time.Hour)
	seedPower(t, mod, userID, holder, manageSwarmAction, time.Hour)
	seedMembership(t, mod, userID, nodeID, 3*time.Hour)
	seedPower(t, mod, holder, nodeID, manageSwarmAction, 2*time.Hour)

	until := mod.manageSwarmUntil().Time()
	if want := time.Now().Add(time.Hour); until.Before(want.Add(-time.Minute)) || until.After(want) {
		t.Errorf("manageSwarmUntil = %v; want the end of the issuer's ManageSwarmAction, about %v", until, want)
	}
}

// TestHoldsReadsSwarmStateNotTheIndex: a management contract that the auth
// index holds and SwarmState lacks gives nothing, and the same contract in
// SwarmState gives its power; a Membership the index alone holds makes no
// member to hold one.
func TestHoldsReadsSwarmStateNotTheIndex(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	member, indexOnly := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, mod, userID, member, time.Hour)
	power := signedUnchecked(powerContract(t, userID, member, manageSwarmAction, time.Hour))
	if err := authority.IndexContract(astral.NewContext(nil), power); err != nil {
		t.Fatalf("index the power: %v", err)
	}
	indexUnchecked(t, authority, membershipContract(t, userID, indexOnly, time.Hour))
	indexUnchecked(t, authority, powerContract(t, userID, indexOnly, manageSwarmAction, time.Hour))

	if mod.Holds(member, manageSwarmAction) {
		t.Error("a management contract the index alone holds gives ManageSwarmAction")
	}
	if mod.Holds(indexOnly, manageSwarmAction) {
		t.Error("a node whose Membership the index alone holds holds ManageSwarmAction")
	}

	if _, err := mod.swarmState.Add(astral.NewContext(nil), power); err != nil {
		t.Fatalf("add the power to SwarmState: %v", err)
	}
	if !mod.Holds(member, manageSwarmAction) {
		t.Error("the management contract in SwarmState gives no ManageSwarmAction")
	}
}
