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
			mod := banModule(t, userID)
			holdContracts(t, mod, c1, c2, foreign)
			for _, id := range c.expel {
				seedBans(t, mod, sampleSigned(userID, id))
			}

			contracts, err := mod.ActiveNodeContracts()
			if err != nil {
				t.Fatalf("ActiveNodeContracts: %v", err)
			}
			if !slices.EqualFunc(contracts, c.wantContracts, sameContract(t)) {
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

// sameContract reports whether two contracts have one object ID.
//
// why the ID: SwarmState returns its own copy of each contract.
func sameContract(t *testing.T) func(a, b *auth.SignedContract) bool {
	return func(a, b *auth.SignedContract) bool {
		return mustID(t, a).IsEqual(mustID(t, b))
	}
}

// contractIDs returns the object IDs of contracts, sorted.
func contractIDs(t *testing.T, contracts []*auth.SignedContract) (ids []string) {
	for _, c := range contracts {
		ids = append(ids, mustID(t, c).String())
	}
	slices.Sort(ids)
	return ids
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

	if _, err := f.mod.ActiveNodeContracts(); !errors.Is(err, errBansUnknown) {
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

// indexRule is the reader of the members before they moved to SwarmState
// (bundle C's ActiveNodeContracts), kept here to pin the move: the
// Memberships userID issued that the auth index holds in force, minus those
// of a subject userID banned, and errBansUnknown before the ban set.
func indexRule(t *testing.T, mod *Module, userID *astral.Identity) ([]*auth.SignedContract, error) {
	t.Helper()
	if !mod.bansBuilt() {
		return nil, errBansUnknown
	}
	contracts, err := mod.Auth.SignedContracts().WithIssuer(userID).WithAction(&user.MemberAction{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("query the auth index: %v", err)
	}
	return slices.DeleteFunc(contracts, func(c *auth.SignedContract) bool {
		return !user.IsMembership(c.Contract) || mod.isExpelled(userID, c.Subject)
	}), nil
}

// TestActiveMembershipsMatchTheIndexRule: with the same contracts in the auth
// index and in SwarmState, activeMemberships answers what the index rule
// answered: a Membership in force and both of a renewal count; an expired
// one, one that expires at the read, one of another user, one with a second
// permit and one of an expelled node do not; and both wait for the bans.
func TestActiveMembershipsMatchTheIndexRule(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	_, mod := connectWalk(t, userID, nodeID)
	now := time.Now()
	contract := func(issuer *astral.Identity, expires time.Time) *auth.Contract {
		c := membershipContract(t, issuer, astral.GenerateIdentity(), time.Hour)
		c.ExpiresAt = astral.Time(expires)
		return c
	}

	inForce := contract(userID, now.Add(time.Hour))
	expired := contract(userID, now.Add(-time.Minute))
	atRead := contract(userID, now)
	foreign := contract(astral.GenerateIdentity(), now.Add(time.Hour))
	extraPermit := contract(userID, now.Add(time.Hour))
	extraPermit.Permits = append(extraPermit.Permits, &auth.Permit{Action: astral.String8(auth.SudoAction{}.ObjectType())})
	banned := contract(userID, now.Add(time.Hour))
	renewal := contract(userID, now.Add(time.Hour))
	renewed := membershipContract(t, userID, renewal.Subject, 2*time.Hour)

	var want []*auth.SignedContract
	for _, c := range []*auth.Contract{inForce, expired, atRead, foreign, extraPermit, banned, renewal, renewed} {
		sc := signedUnchecked(c)
		seedContract(t, mod, sc)
		if c == inForce || c == renewal || c == renewed {
			want = append(want, sc)
		}
	}
	seedBans(t, mod, sampleSigned(userID, banned.Subject))

	fromIndex, err := indexRule(t, mod, userID)
	if err != nil {
		t.Fatalf("index rule: %v", err)
	}
	fromView, err := mod.activeMemberships(now)
	if err != nil {
		t.Fatalf("activeMemberships: %v", err)
	}
	if got, w := contractIDs(t, fromView), contractIDs(t, want); !slices.Equal(got, w) {
		t.Errorf("activeMemberships = %v; want %v", got, w)
	}
	if got, w := contractIDs(t, fromView), contractIDs(t, fromIndex); !slices.Equal(got, w) {
		t.Errorf("activeMemberships = %v; the index rule answers %v", got, w)
	}

	mod.bans.Store(nil)
	if _, err := indexRule(t, mod, userID); !errors.Is(err, errBansUnknown) {
		t.Fatalf("index rule before the bans: %v; want errBansUnknown", err)
	}
	if _, err := mod.activeMemberships(now); !errors.Is(err, errBansUnknown) {
		t.Errorf("activeMemberships before the bans: %v; want errBansUnknown", err)
	}
}

// TestLocalSwarmDedupesARenewal: a member with two Memberships in force is in
// the local swarm once, while both count among the active contracts.
func TestLocalSwarmDedupesARenewal(t *testing.T) {
	e := newMemberEnv(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, a), memberContract(t, e.issuer, b), memberContractFor(t, e.issuer, a, 2*time.Hour))

	if got := e.mod.LocalSwarm(); !slices.EqualFunc(got, []*astral.Identity{a, b}, (*astral.Identity).IsEqual) {
		t.Errorf("LocalSwarm = %v; want [%v %v]", got, a, b)
	}
	if contracts, err := e.mod.ActiveNodeContracts(); err != nil || len(contracts) != 3 {
		t.Errorf("ActiveNodeContracts = %d contracts, %v; want 3", len(contracts), err)
	}
}

// TestActiveNodesOfAForeignTargetIsEmpty: ActiveNodes of another user than the
// active one is empty, even when SwarmState holds Memberships that user
// issued; of the active user it is the local swarm.
func TestActiveNodesOfAForeignTargetIsEmpty(t *testing.T) {
	e := newMemberEnv(t)
	foreignUser, member, foreignNode := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, member), memberContract(t, foreignUser, foreignNode))

	if nodes := e.mod.ActiveNodes(foreignUser); len(nodes) != 0 {
		t.Errorf("ActiveNodes of a foreign user = %v; want none", nodes)
	}
	if nodes := e.mod.ActiveNodes(e.issuer); !slices.EqualFunc(nodes, []*astral.Identity{member}, (*astral.Identity).IsEqual) {
		t.Errorf("ActiveNodes of the active user = %v; want [%v]", nodes, member)
	}
}

// TestMembershipInIgnoresAFormerUser: membershipIn finds only a Membership
// that rests on the user it is given; one of a former user in force is none.
func TestMembershipInIgnoresAFormerUser(t *testing.T) {
	userID, former, node := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := banModule(t, userID)
	if _, err := mod.swarmState.Add(astral.NewContext(nil), memberContract(t, former, node)); err != nil {
		t.Fatal(err)
	}

	if m := mod.membershipIn(userID, node, time.Now()); m != nil {
		t.Fatalf("found the Membership of a former user %v", mustID(t, m))
	}
	if m := mod.membershipIn(former, node, time.Now()); m == nil {
		t.Fatal("found no Membership of the user that issued it")
	}
}

// TestMembershipInIgnoresBans: membershipIn reads no ban on the node, so the
// Membership in force of an expelled node is found; each caller checks the
// ban first.
func TestMembershipInIgnoresBans(t *testing.T) {
	userID, node := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := banModule(t, userID)
	if _, err := mod.swarmState.Add(astral.NewContext(nil), memberContract(t, userID, node)); err != nil {
		t.Fatal(err)
	}
	seedBans(t, mod, sampleSigned(userID, node))

	if m := mod.membershipIn(userID, node, time.Now()); m == nil {
		t.Fatal("found no Membership of an expelled node")
	}
}
