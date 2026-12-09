package user

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// tierArgs pairs each tier argument the ops that add a node accept with the
// tier it names. The empty argument is the default.
var tierArgs = []struct {
	arg  string
	tier user.Tier
}{
	{"", user.TierMember},
	{"member", user.TierMember},
	{"trusted", user.TierTrusted},
	{"privileged_member", user.TierPrivilegedMember},
}

// invalidTierArgs name no tier.
var invalidTierArgs = []string{"owner", "Member", "privileged", "swarm_membership"}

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

func TestParseTier(t *testing.T) {
	for _, tc := range tierArgs {
		got, err := parseTier(tc.arg)
		if err != nil || got != tc.tier {
			t.Errorf("parseTier(%q) = %q, %v; want %q", tc.arg, got, err, tc.tier)
		}
	}
	for _, arg := range invalidTierArgs {
		if got, err := parseTier(arg); !errors.Is(err, usermod.ErrInvalidTier) {
			t.Errorf("parseTier(%q) = %q, %v; want usermod.ErrInvalidTier", arg, got, err)
		}
	}
}

// TestMemberSetHoldsOnlyUserIssuedMemberships: the member set lists the subject
// of every membership the user issued, at any tier, and leaves out a
// membership of any tier from another issuer, a contract with two tier
// permits, and a node contract.
func TestMemberSetHoldsOnlyUserIssuedMemberships(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	var members []*astral.Identity
	for _, tier := range user.Tiers {
		id := astral.GenerateIdentity()
		members = append(members, id)
		f.auth.seed(contractWith(userID, id, tier.Action()))
	}

	var outsiders []*astral.Identity
	outside := func(issuer *astral.Identity, actions ...string) {
		id := astral.GenerateIdentity()
		outsiders = append(outsiders, id)
		f.auth.seed(contractWith(issuer, id, actions...))
	}
	for _, tier := range user.Tiers {
		outside(astral.GenerateIdentity(), tier.Action())
		outside(members[0], tier.Action())
	}
	outside(userID, user.TierMember.Action(), user.TierPrivilegedMember.Action())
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
