package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// requestMembershipOp selects user.request_membership for issueAt.
func requestMembershipOp(m *Module) any { return m.OpRequestMembership }

// TestRequestMembershipIssuesMember: user.request_membership has the user key
// sign a Member membership for the requester when the requester names no tier
// or the member tier.
func TestRequestMembershipIssuesMember(t *testing.T) {
	for _, arg := range []string{"", string(user.TierMember)} {
		t.Run("tier="+arg, func(t *testing.T) {
			userID, requester := astral.GenerateIdentity(), astral.GenerateIdentity()
			objs, signed := issueAt(t, requestMembershipOp, requester, userID, requester, "user.request_membership?tier="+arg)

			requireRefusal(t, objs, errIssuerSignStopped.Error())
			if len(signed) != 1 {
				t.Fatalf("asked the issuer to sign %d contracts; want one", len(signed))
			}
			requireMembership(t, signed[0], userID, requester, user.TierMember)
		})
	}
}

// TestRequestMembershipRefusesTierAboveMember: a requester that asks for a
// tier above member, or for an invalid tier, gets an error and the user key
// signs nothing, although the join policy admits every requester.
func TestRequestMembershipRefusesTierAboveMember(t *testing.T) {
	cases := map[string]error{}
	for _, tier := range user.Tiers {
		if tier != user.TierMember {
			cases[string(tier)] = usermod.ErrTierAboveMember
		}
	}
	for _, arg := range invalidTierArgs {
		cases[arg] = usermod.ErrInvalidTier
	}

	for arg, want := range cases {
		t.Run("tier="+arg, func(t *testing.T) {
			userID, requester := astral.GenerateIdentity(), astral.GenerateIdentity()
			objs, signed := issueAt(t, requestMembershipOp, requester, userID, requester, "user.request_membership?tier="+arg)

			requireRefusal(t, objs, want.Error())
			if len(signed) != 0 {
				t.Fatalf("asked the issuer to sign %d contracts; want none", len(signed))
			}
		})
	}
}
