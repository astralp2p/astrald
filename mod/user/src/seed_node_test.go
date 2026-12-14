package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
)

// The management permits that Holds reads, for the node tests.
// todo: literals until astral-go has the management contracts (next bump);
// they then become the ObjectType of user.ManageSwarmAction and
// user.ManageUserDataAction.
const (
	manageSwarmAction    = "mod.user.manage_swarm_action"
	manageUserDataAction = "mod.user.manage_user_data_action"
)

// powerTo is the contract by which userID gives subject action, a management
// permit (Holds), for an hour. Once Holds reads the management contracts,
// the power counts only while subject also holds a Membership in force.
//
// todo: a membership at the tier Holds reads for action until astral-go has
// the management contracts (next bump): Privileged for ManageSwarmAction,
// Trusted for ManageUserDataAction.
func powerTo(t *testing.T, userID, subject *astral.Identity, action string) *auth.Contract {
	t.Helper()

	tier, ok := map[string]user.Tier{
		manageSwarmAction:    user.TierPrivileged,
		manageUserDataAction: user.TierTrusted,
	}[action]
	if !ok {
		t.Fatalf("power: %q is no management permit", action)
	}
	c, err := user.NewMembership(userID, subject, tier, nil, time.Hour)
	if err != nil {
		t.Fatalf("new power contract: %v", err)
	}
	return c
}

// grantPower has keyNode, which holds the key of userID, give the member
// subject action, a management permit: keyNode signs powerTo as the user and
// subject as its subject, and both add it to their swarm state, which
// indexes it.
//
// why both: a node reads its own powers from its own index, and the test
// needs no wait for a sync.
func grantPower(t *testing.T, keyNode, subject *nodetest.Node, userID *astral.Identity, action string) {
	t.Helper()

	sc := signedBy(t, powerTo(t, userID, subject.Identity(), action), keyNode, subject)
	for _, n := range []*nodetest.Node{keyNode, subject} {
		if _, err := swarmStoreOf(t, n).Add(astral.NewContext(nil), sc); err != nil {
			t.Fatalf("%v adds the power contract to its swarm state: %v", n.Identity(), err)
		}
	}
}
