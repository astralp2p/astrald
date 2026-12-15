package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// migrateModule is a claimed module over the real auth index, whose
// SwarmState admits every entry (connectWalk), with a context to add in. It
// returns the auth module, the module and the user.
func migrateModule(t *testing.T) (*authsrc.Module, *Module, *astral.Identity) {
	t.Helper()
	userID := astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, astral.GenerateIdentity())
	mod.ctx = astral.NewContext(nil)
	return authority, mod, userID
}

// TestMigrateAddsIndexOnlyMembershipsOnce: the first load adds the Membership
// in force that the auth index alone holds, adds nothing the set holds, and
// sets the marker; a later run adds no Membership indexed since.
func TestMigrateAddsIndexOnlyMembershipsOnce(t *testing.T) {
	authority, mod, userID := migrateModule(t)
	held, indexOnly, later := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, mod, userID, held, time.Hour)
	indexUnchecked(t, authority, membershipContract(t, userID, indexOnly, time.Hour))
	before := len(SwarmIDsForTest(mod.swarmState))

	mod.loadSwarmState()

	if !swarmstate.IsMember(mod.swarmState, userID, indexOnly) {
		t.Fatal("the load added no Membership the index alone held")
	}
	if n := len(SwarmIDsForTest(mod.swarmState)); n != before+1 {
		t.Errorf("the set grew by %d entries; want the index-only Membership alone", n-before)
	}
	if !mod.membershipsMigrated() {
		t.Error("the marker is not set")
	}

	indexUnchecked(t, authority, membershipContract(t, userID, later, time.Hour))
	mod.migrateIndexMemberships()
	if swarmstate.IsMember(mod.swarmState, userID, later) {
		t.Error("a second run added a Membership")
	}
}

// TestMigrateSkipsWhenMarked: a node that holds the marker adds nothing.
func TestMigrateSkipsWhenMarked(t *testing.T) {
	authority, mod, userID := migrateModule(t)
	done := astral.Bool(true)
	if err := mod.config.MembershipsMigrated.Set(nil, &done); err != nil {
		t.Fatal(err)
	}
	indexOnly := astral.GenerateIdentity()
	indexUnchecked(t, authority, membershipContract(t, userID, indexOnly, time.Hour))

	mod.migrateIndexMemberships()

	if swarmstate.IsMember(mod.swarmState, userID, indexOnly) {
		t.Error("a marked node added a Membership")
	}
}

// TestMigrateSkipsUnclaimed: an unclaimed node adds nothing and sets no
// marker, so the run after its claim migrates.
func TestMigrateSkipsUnclaimed(t *testing.T) {
	authority, mod, userID := migrateModule(t)
	indexUnchecked(t, authority, membershipContract(t, userID, astral.GenerateIdentity(), time.Hour))
	if err := mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatal(err)
	}

	mod.migrateIndexMemberships()

	if n := len(SwarmIDsForTest(mod.swarmState)); n != 0 {
		t.Errorf("an unclaimed node added %d entries", n)
	}
	if mod.membershipsMigrated() {
		t.Error("an unclaimed node set the marker")
	}
}

// TestMigrateLeavesOutExpiredAndOtherIssuers: an expired Membership, one of
// another user and a contract that carries the member permit with another
// stay out of the set; the marker is set.
func TestMigrateLeavesOutExpiredAndOtherIssuers(t *testing.T) {
	authority, mod, userID := migrateModule(t)
	expired, foreign, extra := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	indexUnchecked(t, authority, membershipContract(t, userID, expired, -time.Minute))
	indexUnchecked(t, authority, membershipContract(t, astral.GenerateIdentity(), foreign, time.Hour))
	extraPermit := membershipContract(t, userID, extra, time.Hour)
	extraPermit.Permits = append(extraPermit.Permits, &auth.Permit{Action: astral.String8(auth.SudoAction{}.ObjectType())})
	indexUnchecked(t, authority, extraPermit)

	mod.migrateIndexMemberships()

	if n := len(SwarmIDsForTest(mod.swarmState)); n != 0 {
		t.Errorf("added %d entries; want none", n)
	}
	if !mod.membershipsMigrated() {
		t.Error("the marker is not set")
	}
}
