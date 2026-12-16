package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

func TestActiveNodeContractsAndNodes(t *testing.T) {
	userID, n1, n2 := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	c1, c2 := adminNetworkMembership(userID, n1), adminNetworkMembership(userID, n2)
	foreign := adminNetworkMembership(astral.GenerateIdentity(), astral.GenerateIdentity())
	// note: n3 holds the manage_swarm power, n4 is a node it admitted, and n5 a
	// node that n1, which holds no such power, admitted.
	n3, n4, n5 := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	c3 := &auth.SignedContract{Contract: membershipOf(t, userID, n3, time.Hour, user.ManageSwarmAction{}.ObjectType())}
	c4 := adminNetworkMembership(n3, n4)
	c5 := adminNetworkMembership(n1, n5)

	cases := []struct {
		name          string
		expel         []*astral.Identity
		wantContracts []*auth.SignedContract
		wantNodes     []*astral.Identity
	}{
		{"no expulsions", nil, []*auth.SignedContract{c1, c2, c3, c4}, []*astral.Identity{n1, n2, n3, n4}},
		{"an expelled node", []*astral.Identity{n2}, []*auth.SignedContract{c1, c3, c4}, []*astral.Identity{n1, n3, n4}},
		{"an expelled manager", []*astral.Identity{n3}, []*auth.SignedContract{c1, c2}, []*astral.Identity{n1, n2}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := withoutBans(&Module{})
			mod.Deps.Auth = &adminNetworkContracts{contracts: []*auth.SignedContract{c1, c2, c3, c4, c5, foreign}}
			for _, id := range c.expel {
				seedBans(t, mod, sampleSigned(userID, id))
			}

			contracts, err := mod.ActiveNodeContracts(userID)
			if err != nil {
				t.Fatalf("ActiveNodeContracts: %v", err)
			}
			if !slices.Equal(contracts, c.wantContracts) {
				t.Errorf("ActiveNodeContracts subjects = %v, want %v", subjects(contracts), subjects(c.wantContracts))
			}

			nodes := mod.ActiveNodes(userID)
			if !slices.EqualFunc(nodes, c.wantNodes, (*astral.Identity).IsEqual) {
				t.Errorf("ActiveNodes = %v, want %v", nodes, c.wantNodes)
			}
		})
	}
}

func subjects(contracts []*auth.SignedContract) (list []*astral.Identity) {
	for _, c := range contracts {
		list = append(list, c.Subject)
	}
	return
}

// TestActiveNodeContractsWaitForTheBans: before Run builds the ban set no
// membership counts, so the swarm is empty and nobody is a member; once the
// set is built, the members count.
func TestActiveNodeContractsWaitForTheBans(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	sibling := f.addSibling()
	f.auth.seed(contractWith(f.userID, sibling, manageSwarmAction))
	f.mod.bans.Store(nil)

	if _, err := f.mod.ActiveNodeContracts(f.userID); !errors.Is(err, errBansUnknown) {
		t.Fatalf("ActiveNodeContracts before the bans: %v; want errBansUnknown", err)
	}
	if swarm := f.mod.LocalSwarm(); len(swarm) != 0 {
		t.Errorf("LocalSwarm before the bans = %v; want empty", swarm)
	}
	if f.mod.IsSwarmMember(sibling) {
		t.Error("a member before the bans: want no member")
	}

	f.mod.refreshBans()
	if !f.mod.IsSwarmMember(sibling) {
		t.Error("a member after the bans: want a member")
	}
}
