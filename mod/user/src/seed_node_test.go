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
var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// powerValidity is how long a management contract of the node tests lasts.
//
// why shorter than the hour of a test Membership: admission refuses a
// management contract that outlasts every Membership of its subject
// (admitManagement), and the Membership is built a moment earlier.
const powerValidity = 30 * time.Minute

// powerTo is the management contract by which userID gives subject action, a
// management permit (Holds), for powerValidity. The power counts only while
// subject also holds a Membership in force.
func powerTo(t *testing.T, userID, subject *astral.Identity, action string) *auth.Contract {
	t.Helper()

	c, err := user.NewManagementContract(userID, subject, action, astral.Time(time.Now().Add(powerValidity)))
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
