package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func TestActiveNodeContractsAndNodes(t *testing.T) {
	userID, n1, n2 := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	c1, c2 := adminNetworkMembership(userID, n1), adminNetworkMembership(userID, n2)
	foreign := adminNetworkMembership(astral.GenerateIdentity(), astral.GenerateIdentity())

	cases := []struct {
		name          string
		expel         []*astral.Identity
		wantContracts []*auth.SignedContract
		wantNodes     []*astral.Identity
	}{
		{"no expulsions", nil, []*auth.SignedContract{c1, c2}, []*astral.Identity{n1, n2}},
		{"an expelled node", []*astral.Identity{n2}, []*auth.SignedContract{c1}, []*astral.Identity{n1}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := withoutBans(&Module{})
			mod.Deps.Auth = &adminNetworkContracts{contracts: []*auth.SignedContract{c1, c2, foreign}}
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
// membership counts, so the swarm is empty and nobody is a member or holds a
// power; once the set is built, the members count.
func TestActiveNodeContractsWaitForTheBans(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	sibling := f.addSibling()
	power := contractWith(f.userID, sibling, manageSwarmAction)
	// why earlier: Admit takes a management contract that ends no later than
	// a Membership of its subject.
	power.ExpiresAt = astral.Time(time.Now().Add(30 * time.Minute))
	if !f.seedContract(power) {
		t.Fatal("SwarmState refused the ManageSwarmAction contract")
	}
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
	if f.mod.Holds(sibling, manageSwarmAction) {
		t.Error("a member before the bans: want no power")
	}

	f.mod.refreshBans()
	if !f.mod.IsSwarmMember(sibling) {
		t.Error("a member after the bans: want a member")
	}
	if !f.mod.Holds(sibling, manageSwarmAction) {
		t.Error("a holder after the bans: want ManageSwarmAction")
	}
}
