package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// The power roles the fixtures issue.
var (
	managerRole = user.SwarmManagerRole{}.ObjectType()
	trustedRole = user.SwarmTrustedMemberRole{}.ObjectType()
)

// managesSwarm is the powers of a Privileged node, for the fixtures that take
// the powers of a member; nil is a Member.
var managesSwarm = []string{managerRole}

// seedMember indexes, unchecked (indexUnchecked), the Membership issuer gives
// subject with the power roles of powers, expiring after validity; a negative
// validity indexes one that has already expired.
func seedMember(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	indexUnchecked(t, authority, membershipOf(t, issuer, subject, validity, powers...))
}

func roleChecks(ctx *astral.Context, authority *authsrc.Module, id *astral.Identity) [3]bool {
	check := auth.RoleCheck{Check: auth.NewCheck(id)}
	return [3]bool{
		authority.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: check}),
		authority.Authorize(ctx, &user.SwarmTrustedMemberRole{RoleCheck: check}),
		authority.Authorize(ctx, &user.SwarmMemberRole{RoleCheck: check}),
	}
}

// TestSwarmRolesWalk: the user holds every role. A node holds the roles its
// Membership, or a later contract of the user, carries, and the roles below
// them. A node a manager admitted holds the trusted-member and member roles
// its Membership carries, and none once the manager is expelled; a manager
// makes no manager, and a member admits nobody. An expelled node and no
// identity hold none.
func TestSwarmRolesWalk(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarm, data, bare, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	promoted, admitted, admittedByBare, admittedByExpelled, admittedSwarm :=
		astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarm, time.Hour, managerRole)
	seedMember(t, authority, userID, data, time.Hour, trustedRole)
	seedMember(t, authority, userID, bare, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, managerRole)
	seedMember(t, authority, userID, promoted, time.Hour)
	indexPermit(t, authority, userID, promoted, managerRole, 0)
	seedMember(t, authority, swarm, admitted, time.Hour, trustedRole)
	seedMember(t, authority, bare, admittedByBare, time.Hour, trustedRole)
	seedMember(t, authority, expelled, admittedByExpelled, time.Hour, trustedRole)
	seedMember(t, authority, swarm, admittedSwarm, time.Hour, managerRole)
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want [3]bool // manager, trusted member, member
	}{
		{"the user", userID, [3]bool{true, true, true}},
		{"this node", nodeID, [3]bool{false, false, true}},
		{"a node whose Membership carries the manager role", swarm, [3]bool{true, true, true}},
		{"a node whose Membership carries the trusted-member role", data, [3]bool{false, true, true}},
		{"a node whose Membership carries no power", bare, [3]bool{false, false, true}},
		{"a node the user later made a manager by a contract", promoted, [3]bool{true, true, true}},
		{"an expelled node", expelled, [3]bool{false, false, false}},
		{"a node a manager admitted", admitted, [3]bool{false, true, true}},
		{"a node a member admitted", admittedByBare, [3]bool{false, false, false}},
		{"a node an expelled manager admitted", admittedByExpelled, [3]bool{false, false, false}},
		{"a node a manager admitted as a manager", admittedSwarm, [3]bool{false, false, true}},
		{"no identity", nil, [3]bool{false, false, false}},
	} {
		if got := roleChecks(ctx, authority, c.id); got != c.want {
			t.Errorf("%s: manager, trusted member, member = %v; want %v", c.name, got, c.want)
		}
	}
}

// TestManageSwarmBridgesTheManagerRole: the former manage_swarm power passes
// for a holder of the manager role acting as itself, and the index refuses a
// contract a manager signs for it.
func TestManageSwarmBridgesTheManagerRole(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	manager, trusted, delegate := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, manager, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	refusePermit(t, authority, manager, delegate, user.ManageSwarmAction{}.ObjectType(), 0)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"a manager", manager, true},
		{"a trusted member", trusted, false},
		{"the subject of a manager's contract", delegate, false},
	} {
		if got := authority.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(c.id)}); got != c.want {
			t.Errorf("%s: ManageSwarmAction %v; want %v", c.name, got, c.want)
		}
	}
}
