package user

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// requireRefusal fails unless objs is one error that reads want.
func requireRefusal(t *testing.T, objs []astral.Object, want string) {
	t.Helper()

	if len(objs) != 1 {
		t.Fatalf("answered %v; want one error", objs)
	}
	e, ok := objs[0].(astral.Error)
	if !ok || e.Error() != want {
		t.Fatalf("answered %v; want %q", objs[0], want)
	}
}

// TestMemberSetHoldsOnlyUserIssuedMemberships: the member set lists the subject
// of every Membership the user issued, with or without a power role, and
// leaves out a Membership from another issuer, a contract with a power role
// alone, a contract with the former member permit, and a node contract.
func TestMemberSetHoldsOnlyUserIssuedMemberships(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	member := user.SwarmMemberRole{}.ObjectType()

	var members []*astral.Identity
	for i := range 3 {
		id := astral.GenerateIdentity()
		members = append(members, id)
		actions := []string{member}
		if i == 1 {
			actions = append(actions, user.SwarmManagerRole{}.ObjectType())
		}
		f.seedMember(contractWith(userID, id, actions...))
	}

	var outsiders []*astral.Identity
	outside := func(issuer *astral.Identity, actions ...string) {
		id := astral.GenerateIdentity()
		outsiders = append(outsiders, id)
		f.auth.seed(contractWith(issuer, id, actions...))
	}
	outside(astral.GenerateIdentity(), member)
	outside(members[0], member)
	outside(userID, user.SwarmManagerRole{}.ObjectType())
	outside(userID, user.SwarmTrustedMemberRole{}.ObjectType())
	outside(userID, user.MemberAction{}.ObjectType())
	// note: the action of the node contract that a membership replaced.
	outside(userID, "mod.user.swarm_membership_action")

	swarm := f.mod.LocalSwarm()
	for _, id := range members {
		if !slices.ContainsFunc(swarm, id.IsEqual) || !f.mod.IsSwarmMember(id) {
			t.Errorf("member %v is not in the member set", id)
		}
	}
	for _, id := range outsiders {
		if slices.ContainsFunc(swarm, id.IsEqual) || f.mod.IsSwarmMember(id) {
			t.Errorf("%v is in the member set without a membership from the user", id)
		}
	}
	if len(swarm) != len(members) {
		t.Errorf("member set lists %d nodes; want %d", len(swarm), len(members))
	}
}
