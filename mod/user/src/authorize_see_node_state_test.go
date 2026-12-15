package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func seeNodeStateAction(actor *astral.Identity) *auth.SeeNodeStateAction {
	return &auth.SeeNodeStateAction{Action: auth.NewAction(actor)}
}

// TestSeeNodeStateGrantsUserNodeAndSwarmManager pins the default holders of
// SeeNodeState on a claimed node: the user identity, this node and a
// ManageSwarmAction holder, and nobody else. A ManageUserDataAction holder and
// a Member are refused.
//
// note: the contract fixtures are the AdminNetwork table's, shared in-package.
func TestSeeNodeStateGrantsUserNodeAndSwarmManager(t *testing.T) {
	mod, f := swarmFixture(t)

	for _, c := range f.cases(manageSwarmAction) {
		if got := mod.AuthorizeSeeNodeState(nil, seeNodeStateAction(c.actor)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestSeeNodeStateGrantsTheNodeOnUnclaimedNode: before any user exists, the
// node's own identity still reads its state, and a stranger still does not.
func TestSeeNodeStateGrantsTheNodeOnUnclaimedNode(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}

	if !mod.AuthorizeSeeNodeState(nil, &auth.SeeNodeStateAction{Action: auth.NewAction(nodeID)}) {
		t.Fatal("the node must read its own state on an unclaimed node")
	}

	if mod.AuthorizeSeeNodeState(nil, &auth.SeeNodeStateAction{Action: auth.NewAction(astral.GenerateIdentity())}) {
		t.Fatal("a stranger must not read the state of an unclaimed node")
	}
}

// swarmIDs holds the identities of a claimed node's swarm fixture.
type swarmIDs struct {
	user, node, swarmManager, dataManager, member, expelled, outsider *astral.Identity
}

type authzCase struct {
	name  string
	actor *astral.Identity
	want  bool
}

// cases lists every actor kind and the verdict of the default rule user + this
// node. admitted is the management permit whose holder in this swarm the rule
// also admits, or "" for none.
func (f swarmIDs) cases(admitted string) []authzCase {
	return []authzCase{
		{"the user identity", f.user, true},
		{"this node", f.node, true},
		{"a ManageSwarmAction holder", f.swarmManager, admitted == manageSwarmAction},
		{"a ManageUserDataAction holder", f.dataManager, admitted == manageUserDataAction},
		{"a current swarm member", f.member, false},
		{"an expelled ManageSwarmAction holder", f.expelled, false},
		{"a ManageSwarmAction holder of another user's swarm", f.outsider, false},
		{"a stranger", astral.GenerateIdentity(), false},
		// note: a zero actor must not match the nil identity an unclaimed node answers.
		{"a zero actor", &astral.Identity{}, false},
		{"a nil actor", nil, false},
	}
}

// swarmFixture builds a claimed node whose swarm holds a ManageSwarmAction
// holder, a ManageUserDataAction holder, a current member and an expelled
// ManageSwarmAction holder, and a ManageSwarmAction holder of another user's
// swarm.
func swarmFixture(t *testing.T) (*Module, swarmIDs) {
	t.Helper()
	f := swarmIDs{
		user: astral.GenerateIdentity(), node: astral.GenerateIdentity(),
		swarmManager: astral.GenerateIdentity(), dataManager: astral.GenerateIdentity(),
		member: astral.GenerateIdentity(), expelled: astral.GenerateIdentity(),
		outsider: astral.GenerateIdentity(),
	}

	mod := banModule(t, f.user)
	mod.node = &identityNode{id: f.node}
	holdContracts(t, mod,
		adminNetworkMembership(f.user, f.node),
		&auth.SignedContract{Contract: membershipContract(t, f.user, f.swarmManager, time.Hour)},
		&auth.SignedContract{Contract: powerContract(t, f.user, f.swarmManager, manageSwarmAction, time.Hour)},
		&auth.SignedContract{Contract: membershipContract(t, f.user, f.dataManager, time.Hour)},
		&auth.SignedContract{Contract: powerContract(t, f.user, f.dataManager, manageUserDataAction, time.Hour)},
		adminNetworkMembership(f.user, f.member),
		&auth.SignedContract{Contract: membershipContract(t, f.user, f.expelled, time.Hour)},
		&auth.SignedContract{Contract: powerContract(t, f.user, f.expelled, manageSwarmAction, time.Hour)},
		&auth.SignedContract{Contract: membershipContract(t, astral.GenerateIdentity(), f.outsider, time.Hour)},
		&auth.SignedContract{Contract: powerContract(t, astral.GenerateIdentity(), f.outsider, manageSwarmAction, time.Hour)},
	)
	seedBans(t, mod, sampleSigned(f.user, f.expelled))

	// note: the fixture is live only if the member is in the swarm and the
	// holders hold their management permits.
	if !slicesContainsIdentity(mod.LocalSwarm(), f.member) {
		t.Fatal("fixture: the current member is not in LocalSwarm")
	}
	if !mod.Holds(f.swarmManager, manageSwarmAction) {
		t.Fatal("fixture: the ManageSwarmAction holder holds no ManageSwarmAction")
	}
	if !mod.Holds(f.dataManager, manageUserDataAction) {
		t.Fatal("fixture: the ManageUserDataAction holder holds no ManageUserDataAction")
	}

	return mod, f
}

func slicesContainsIdentity(ids []*astral.Identity, id *astral.Identity) bool {
	for _, x := range ids {
		if x.IsEqual(id) {
			return true
		}
	}
	return false
}
