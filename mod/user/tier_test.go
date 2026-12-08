package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/user"
)

func TestAtLeastRanksTheTiersLowestFirst(t *testing.T) {
	cases := []struct {
		t, min user.Tier
		want   bool
	}{
		{user.TierMember, user.TierMember, true},
		{user.TierMember, user.TierTrusted, false},
		{user.TierMember, user.TierPrivilegedMember, false},
		{user.TierTrusted, user.TierMember, true},
		{user.TierTrusted, user.TierTrusted, true},
		{user.TierTrusted, user.TierPrivilegedMember, false},
		{user.TierPrivilegedMember, user.TierMember, true},
		{user.TierPrivilegedMember, user.TierTrusted, true},
		{user.TierPrivilegedMember, user.TierPrivilegedMember, true},
	}
	for _, c := range cases {
		if got := AtLeast(c.t, c.min); got != c.want {
			t.Errorf("AtLeast(%q, %q) = %v; want %v", c.t, c.min, got, c.want)
		}
	}
}

// TestAtLeastFailsClosedOnAnInvalidTier: a tier the code does not know never
// qualifies, and never sets a bar anything passes.
func TestAtLeastFailsClosedOnAnInvalidTier(t *testing.T) {
	for _, bad := range []user.Tier{"", "owner", "Member"} {
		for _, valid := range user.Tiers {
			if AtLeast(bad, valid) {
				t.Errorf("AtLeast(%q, %q) = true; want false", bad, valid)
			}
			if AtLeast(valid, bad) {
				t.Errorf("AtLeast(%q, %q) = true; want false", valid, bad)
			}
		}
	}
}
