package user

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

const notMembershipText = "contract is not a membership"

func notMembership(err error) bool { return err != nil && err.Error() == notMembershipText }

// TestValidateActiveContract: the active contract is a membership of exactly
// one tier, of any tier; no tier permit, two, or a node contract is refused.
func TestValidateActiveContract(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: &indexAuth{}}, node: &identityNode{id: nodeID}}

	type validateCase struct {
		name     string
		contract func() *auth.SignedContract
		check    func(error) bool
		want     string
	}
	cases := []validateCase{
		{"valid membership", func() *auth.SignedContract {
			return nodeContract(userID, nodeID)
		}, func(err error) bool { return err == nil }, "nil"},

		{"another subject", func() *auth.SignedContract {
			return nodeContract(userID, astral.GenerateIdentity())
		}, func(err error) bool {
			return err != nil && err.Error() == "local node is not the subject of the contract"
		}, "local node is not the subject of the contract"},

		{"self-issued", func() *auth.SignedContract {
			return nodeContract(nodeID, nodeID)
		}, func(err error) bool {
			return err != nil && err.Error() == "local node is the issuer of the contract"
		}, "local node is the issuer of the contract"},

		{"expired", func() *auth.SignedContract {
			sc := nodeContract(userID, nodeID)
			sc.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
			return sc
		}, func(err error) bool { return errors.Is(err, auth.ErrContractExpired) }, auth.ErrContractExpired.Error()},

		{"no tier permit", func() *auth.SignedContract {
			return contractWith(userID, nodeID, auth.SeeObjectsAction{}.ObjectType())
		}, notMembership, notMembershipText},

		{"two tier permits", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.TierMember.Action(), user.TierPrivilegedMember.Action())
		}, notMembership, notMembershipText},

		{"one tier permit twice", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.TierTrusted.Action(), user.TierTrusted.Action())
		}, notMembership, notMembershipText},

		// note: the action of the node contract that a membership replaced.
		{"a node contract", func() *auth.SignedContract {
			return contractWith(userID, nodeID, "mod.user.swarm_membership_action")
		}, notMembership, notMembershipText},

		{"forged issuer signature", func() *auth.SignedContract {
			sc := nodeContract(userID, nodeID)
			sc.IssuerSig = forgedSig()
			return sc
		}, func(err error) bool {
			return err != nil && strings.HasPrefix(err.Error(), "verify:")
		}, "an error prefixed verify:"},
	}

	for _, tier := range user.Tiers {
		cases = append(cases, validateCase{"a " + tier.String() + " membership", func() *auth.SignedContract {
			return contractWith(userID, nodeID, tier.Action())
		}, func(err error) bool { return err == nil }, "nil"})
	}

	for _, c := range cases {
		if err := mod.validateActiveContract(c.contract()); !c.check(err) {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
}
