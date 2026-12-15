package user_test

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// userModOf returns the user module of n.
func userModOf(n *nodetest.Node) *usersrc.Module {
	return n.Modules().Find("user").(*usersrc.Module)
}

// TestHolderAdoptedNodeCountsOnEveryMember: a, a node claimed from the user's
// words, holds ManageSwarmAction and adopts a fresh node c under its own
// identity. The call returns a Membership from a that ends no later than a's
// ManageSwarmAction contract, the set holds no signature of the user on its
// proposal, c reads the user as its swarm's user, and node1, a and c count c
// as a member and list it in their local swarm (child 4).
func TestHolderAdoptedNodeCountsOnEveryMember(t *testing.T) {
	n1 := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n1.Bootstrap("")
	userID := claim.Identity
	a := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, n1, a)
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(c)

	ctx, cancel := netContext()
	defer cancel()
	m, err := userOn(a, a, a.Identity()).Adopt(ctx, c.Identity().String())
	if err != nil {
		t.Fatalf("user.adopt of %v by the node %v: %v", c.Identity(), a.Identity(), err)
	}
	requireMembership(t, m, a.Identity(), c.Identity())

	storeA := swarmStoreOf(t, a)
	var power *auth.SignedContract
	storeA.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if action, isPower := user.ManagementOf(sc.Contract); ok && isPower && action == manageSwarmAction && sc.Subject.IsEqual(a.Identity()) {
			power = sc
		}
		return power == nil
	})
	if power == nil || m.ExpiresAt.Time().After(power.ExpiresAt.Time()) {
		t.Fatalf("the Membership ends at %v; want no later than a's ManageSwarmAction contract %v", m.ExpiresAt, power)
	}
	p := proposalIn(storeA, a.Identity(), m.RequestID)
	if p == nil || signatureIn(storeA, resolveID(t, p), userID) != nil {
		t.Fatal("a does not hold a proposal of the Membership, or holds a signature of the user on it")
	}
	if got := userModOf(c).Identity(); !got.IsEqual(userID) {
		t.Fatalf("c reads %v as its swarm's user; want %v", got, userID)
	}

	for _, n := range []*nodetest.Node{n1, a, c} {
		mod := userModOf(n)
		nodetest.WaitFor(t, "a member counts c", func() bool {
			return mod.IsSwarmMember(c.Identity()) &&
				slices.ContainsFunc(mod.LocalSwarm(), c.Identity().IsEqual)
		})
	}
	settleJoins(t, n1, a, c)
}

// TestNonHolderNodeAdoptWaitsForUser: on a member that holds no
// ManageSwarmAction, user.adopt by the member itself proposes the user's
// Membership, and the request waits for the user's approval.
func TestNonHolderNodeAdoptWaitsForUser(t *testing.T) {
	a := runClaimed(t, "")
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(a)
	joinWhileUserAnswers(t, c, a, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(b)

	requireAdoptWaitsForTheUser(t, c, a, c.Identity(), b.Identity())
	settleJoins(t, a, c, b)
}

// TestManagerAdoptsWithTheNodeKey: the appointed manager of a node that holds
// ManageSwarmAction adopts a fresh node, and the node issues its Membership
// with the node key.
func TestManagerAdoptsWithTheNodeKey(t *testing.T) {
	n, manager := runManagedClaimed(t)
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.AddEndpoint(c)

	ctx, cancel := netContext()
	defer cancel()
	m, err := userOn(n, n, manager).Adopt(ctx, c.Identity().String())
	if err != nil {
		t.Fatalf("user.adopt of %v by the manager of %v: %v", c.Identity(), n.Identity(), err)
	}
	requireMembership(t, m, n.Identity(), c.Identity())
	settleJoins(t, n, c)
}
