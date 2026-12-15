package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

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

// The management permits the fixtures issue.
var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// managesSwarm is the powers of a Privileged node, for the fixtures that take
// the powers of a member; nil is a Member.
var managesSwarm = []string{manageSwarmAction}

// seedMember indexes, unchecked (indexUnchecked), the Membership issuer gives
// subject and a management contract of each of powers, all expiring after
// validity; a negative validity indexes ones that have already expired.
func seedMember(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, validity time.Duration, powers ...string) {
	t.Helper()
	// why: user.NewMembership refuses a validity that is not positive, and an
	// expired row needs one.
	m := membershipOf(t, issuer, subject, time.Hour)
	m.ExpiresAt = astral.Time(time.Now().Add(validity))
	indexUnchecked(t, authority, m)
	for _, action := range powers {
		indexUnchecked(t, authority, powerContract(t, issuer, subject, action, validity))
	}
}

// TestManageActionsWalk: the auth walk allows ManageSwarmAction and
// ManageUserDataAction to the user and to a node that holds a user→node
// contract carrying the permit, and refuses a node without one, a node with
// only the other power, a node a Privileged node signed the permit to, an
// expelled node and no identity.
func TestManageActionsWalk(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarm, data, bare, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	passed := astral.GenerateIdentity()
	seedMember(t, authority, userID, swarm, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, data, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, bare, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, manageSwarmAction)
	// why: the user's contract carries Delegation 0, so the walk refuses the
	// hop above a contract its holder signs.
	seedMember(t, authority, userID, passed, time.Hour)
	indexUnchecked(t, authority, powerContract(t, swarm, passed, manageSwarmAction, time.Hour))
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want [2]bool // ManageSwarmAction, ManageUserDataAction
	}{
		{"the user", userID, [2]bool{true, true}},
		{"a node with a ManageSwarmAction contract", swarm, [2]bool{true, false}},
		{"a node with a ManageUserDataAction contract", data, [2]bool{false, true}},
		{"a node with no management contract", bare, [2]bool{false, false}},
		{"a node a Privileged node signed ManageSwarmAction to", passed, [2]bool{false, false}},
		{"an expelled node", expelled, [2]bool{false, false}},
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
