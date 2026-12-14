package user

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

const notMembershipText = "contract is not a membership"

func notMembership(err error) bool { return err != nil && err.Error() == notMembershipText }

// TestValidateActiveContract: the active contract is a Membership; no member
// permit, a second permit, a management contract, a former tier permit or a
// node contract is refused.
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
			return contractWith(userID, nodeID, auth.SeeObjectsAction{}.ObjectType())
		}, notMembership, notMembershipText},

		{"member and management permits", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.MemberAction{}.ObjectType(), user.ManageSwarmAction{}.ObjectType())
		}, notMembership, notMembershipText},

		{"member permit twice", func() *auth.SignedContract {
			return contractWith(userID, nodeID, user.MemberAction{}.ObjectType(), user.MemberAction{}.ObjectType())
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

	for _, action := range user.ManagementActions {
		cases = append(cases, validateCase{"a management contract of " + action, func() *auth.SignedContract {
			return contractWith(userID, nodeID, action)
		}, notMembership, notMembershipText})
	}
	// note: the permits of the tiers that the Membership and the management
	// contracts replaced.
	for _, action := range []string{"mod.user.trusted_action", "mod.user.privileged_action"} {
		cases = append(cases, validateCase{"a former tier permit " + action, func() *auth.SignedContract {
			return contractWith(userID, nodeID, action)
		}, notMembership, notMembershipText})
	}

	for _, c := range cases {
		if err := mod.validateActiveContract(c.contract()); !c.check(err) {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
}

// TestOldTierClaimClearedAtStart: a node claimed before the tiers were
// replaced holds an active contract whose one permit is a former tier
// permit; the first start clears it, so the node starts unclaimed and is
// claimed again (child 9).
func TestOldTierClaimClearedAtStart(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: &indexAuth{}}, node: &identityNode{id: nodeID}, log: log.New(nodeID)}
	old := contractWith(userID, nodeID, "mod.user.privileged_action")
	if err := mod.config.ActiveContract.Set(nil, old); err != nil {
		t.Fatalf("seed the active contract: %v", err)
	}

	mod.onActiveContractChanged(mod.ActiveContract())

	if ac := mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v after the start; want none", ac.Permits)
	}
}
