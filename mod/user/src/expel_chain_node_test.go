package user_test

import (
	"slices"
	"testing"

	"github.com/astralp2p/astrald/core/nodetest"
)

// TestExpelledHolderVoidsAdoptedNode: a, a node claimed from the user's
// words, holds ManageSwarmAction and adopts c with its node key; b, another
// member, counts c. Once the user on node1 expels a, node1 and b count
// neither a nor c, and c, which no longer counts as a member, takes the
// pushed ban and leaves the swarm (c4_voided).
func TestExpelledHolderVoidsAdoptedNode(t *testing.T) {
	n1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n1.Bootstrap("")
	a := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, n1, a)
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, n1, b)
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(c)

	ctx, cancel := netContext()
	defer cancel()
	m, err := userOn(a, a, a.Identity()).Adopt(ctx, c.Identity().String())
	if err != nil {
		t.Fatalf("user.adopt of %v by the node %v: %v", c.Identity(), a.Identity(), err)
	}
	requireMembership(t, m, a.Identity(), c.Identity())
	for _, n := range []*nodetest.Node{n1, b} {
		mod := userModOf(n)
		nodetest.WaitFor(t, "a member counts c", func() bool { return mod.IsSwarmMember(c.Identity()) })
	}

	if _, err := userModOf(n1).Expel(ctx, a.Identity()); err != nil {
		t.Fatalf("expel %v: %v", a.Identity(), err)
	}

	for _, n := range []*nodetest.Node{n1, b} {
		mod := userModOf(n)
		nodetest.WaitFor(t, "a member drops a and c", func() bool {
			local := mod.LocalSwarm()
			return !mod.IsSwarmMember(a.Identity()) && !mod.IsSwarmMember(c.Identity()) &&
				!slices.ContainsFunc(local, a.Identity().IsEqual) && !slices.ContainsFunc(local, c.Identity().IsEqual)
		})
	}
	modC := userModOf(c)
	nodetest.WaitFor(t, "c leaves the swarm", func() bool { return modC.ActiveContract() == nil })
}
