package user_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// TestFollowOfMemberThatDidNotKnowThisNodeReopens: node a knows node b as a
// member, b does not know a. b refuses the first follow of a; a follows b
// again once b has learned a from its own follow of a, so an entry added on b
// reaches a.
func TestFollowOfMemberThatDidNotKnowThisNodeReopens(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	storeA := swarmStoreOf(t, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.Bootstrap(string(claim.Mnemonic))
	storeB := swarmStoreOf(t, b)
	nodetest.WaitFor(t, "the active contracts in the swarm states", func() bool {
		return storeA.Head() == claimEntries && storeB.Head() == claimEntries
	})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	if _, err := storeA.Add(ctx, activeContractOf(b)); err != nil {
		t.Fatalf("add the active contract of b on a: %v", err)
	}
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	idA, err := astral.ResolveObjectID(activeContractOf(a))
	if err != nil {
		t.Fatal(err)
	}
	nodetest.WaitFor(t, "b holds the active contract of a", func() bool { return storeB.Has(idA) })

	added, err := storeB.Add(ctx, membershipFrom(t, ctx, b, claim.Identity))
	if err != nil {
		t.Fatalf("add a membership on b: %v", err)
	}
	nodetest.WaitFor(t, "a holds the membership added on b", func() bool { return storeA.Has(added) })
}

func activeContractOf(n *nodetest.Node) *auth.SignedContract {
	return n.Modules().Find("user").(*usersrc.Module).ActiveContract()
}

// claimEntries is how many entries a claim adds to SwarmState: the
// Membership and one management contract of each power.
var claimEntries = uint64(1 + len(user.ManagementActions))

// claimOf returns the contracts of the claim of n that its swarm state holds:
// those the user issued to n.
func claimOf(t *testing.T, n *nodetest.Node) (claim []*auth.SignedContract) {
	t.Helper()
	userID := activeContractOf(n).Issuer
	swarmStoreOf(t, n).Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok && sc.Issuer.IsEqual(userID) && sc.Subject.IsEqual(n.Identity()) {
			claim = append(claim, sc)
		}
		return true
	})
	return claim
}
