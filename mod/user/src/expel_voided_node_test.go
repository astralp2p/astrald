package user_test

import (
	"testing"

	"github.com/astralp2p/astrald/core/nodetest"
)

// TestExpelOfAManagerVoidsTheNodeItAdmitted: m, a member with the
// manage_swarm power, adopts c with its own key. Once the user expels m, c no
// longer counts as a member, receives the ban of m, and leaves the swarm.
func TestExpelOfAManagerVoidsTheNodeItAdmitted(t *testing.T) {
	a := runClaimed(t, "")
	m := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	m.AddEndpoint(a)
	joinWhileUserAnswers(t, m, a, a, "manage_swarm")
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	m.AddEndpoint(c)

	ctx, cancel := netContext()
	defer cancel()
	mc, err := userOn(m, m, m.Identity()).Adopt(ctx, c.Identity().String(), "")
	if err != nil {
		t.Fatalf("user.adopt of %v on %v as the node: %v", c.Identity(), m.Identity(), err)
	}
	requireMembership(t, mc, m.Identity(), c.Identity())
	nodetest.WaitFor(t, "the user's node counts the adopted node", func() bool {
		return usersOf(a).IsSwarmMember(c.Identity())
	})

	if _, err := usersOf(a).Expel(ctx, m.Identity()); err != nil {
		t.Fatalf("expel %v: %v", m.Identity(), err)
	}
	nodetest.WaitFor(t, "the adopted node leaves the swarm", func() bool { return activeContractOf(c) == nil })
	if usersOf(a).IsSwarmMember(c.Identity()) {
		t.Fatal("the user's node counts the adopted node after the expel of its issuer")
	}
}
