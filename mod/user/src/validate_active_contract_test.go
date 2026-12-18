package user

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

const notMembershipText = "contract is not a membership"

func notMembership(err error) bool { return err != nil && err.Error() == notMembershipText }

// TestValidateActiveContract: the active contract is a Membership, with or
// without power permits; a contract with no member permit, such as a management
// contract, a former tier contract or a node contract, is refused.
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

		{"no member permit", func() *auth.SignedContract {
			return contractWith(userID, nodeID, objects.ReadObjectAction{}.ObjectType())
		}, notMembership, notMembershipText},

		{"member and manager roles", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.SwarmMemberRole{}.ObjectType(), user.SwarmManagerRole{}.ObjectType())
		}, func(err error) bool { return err == nil }, "nil"},

		{"a manager role contract", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.SwarmManagerRole{}.ObjectType())
		}, notMembership, notMembershipText},

		{"the former member permit", func() *auth.SignedContract {
			return contractWith(userID, nodeID, "mod.user.member_action", "mod.user.manage_swarm_action")
		}, notMembership, notMembershipText},

		// note: a former trusted or privileged tier contract is no Membership.
		{"a former tier permit", func() *auth.SignedContract {
			return contractWith(userID, nodeID, "mod.user.trusted_action")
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

	for _, c := range cases {
		if err := mod.validateActiveContract(c.contract()); !c.check(err) {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
}
