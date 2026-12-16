package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// The management permits the fixtures issue.
var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// managesSwarm is the powers of a Privileged node, for the fixtures that take
// the powers of a member; nil is a Member.
var managesSwarm = []string{manageSwarmAction}

// seedMember indexes, unchecked (indexUnchecked), the Membership issuer gives
// subject with the permits of powers, expiring after validity; a negative
// validity indexes one that has already expired.
func seedMember(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	indexUnchecked(t, authority, membershipOf(t, issuer, subject, validity, powers...))
}

// TestManageActionsWalk: the auth walk allows ManageSwarmAction and
// ManageUserDataAction to the user and to a node whose Membership, or a later
// contract the user issued to it, carries the permit, and refuses a node
// without one, a node with only the other power, an expelled node and no
// identity. A node a manager admitted holds manage_user_data and nothing
// more, and holds none once the manager is expelled.
func TestManageActionsWalk(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarm, data, bare, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	promoted, admitted, admittedByBare, admittedByExpelled, admittedSwarm :=
		astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarm, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, data, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, bare, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, promoted, time.Hour)
	indexPermit(t, authority, userID, promoted, manageSwarmAction, 0)
	seedMember(t, authority, swarm, admitted, time.Hour, manageUserDataAction)
	seedMember(t, authority, bare, admittedByBare, time.Hour, manageUserDataAction)
	seedMember(t, authority, expelled, admittedByExpelled, time.Hour, manageUserDataAction)
	seedMember(t, authority, swarm, admittedSwarm, time.Hour, manageSwarmAction)
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want [2]bool // ManageSwarmAction, ManageUserDataAction
	}{
		{"the user", userID, [2]bool{true, true}},
		{"a node whose Membership carries ManageSwarmAction", swarm, [2]bool{true, false}},
		{"a node whose Membership carries ManageUserDataAction", data, [2]bool{false, true}},
		{"a node whose Membership carries no power", bare, [2]bool{false, false}},
		{"a node the user later gave ManageSwarmAction by a contract", promoted, [2]bool{true, false}},
		{"an expelled node", expelled, [2]bool{false, false}},
		{"a node a manager admitted", admitted, [2]bool{false, true}},
		{"a node a Member admitted", admittedByBare, [2]bool{false, false}},
		{"a node an expelled manager admitted", admittedByExpelled, [2]bool{false, false}},
		{"a node a manager admitted with ManageSwarmAction", admittedSwarm, [2]bool{false, false}},
		{"no identity", nil, [2]bool{false, false}},
	} {
		got := [2]bool{
			authority.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(c.id)}),
			authority.Authorize(ctx, &user.ManageUserDataAction{Action: auth.NewAction(c.id)}),
		}
		if got != c.want {
			t.Errorf("%s: ManageSwarmAction, ManageUserDataAction = %v; want %v", c.name, got, c.want)
		}
	}
}
