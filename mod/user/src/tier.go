package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// TierOf returns the highest tier among the active memberships the local user
// issued to id. It returns false for a zero id, on an unclaimed node, for an
// expelled id, and when the memberships or the ban store cannot be read.
//
// why the highest: the auth walk honours every active contract at once, and
// each tier holds the powers of the tiers below it.
// note: a node is demoted only by expel or by expiry of its higher membership.
// note: this node's own tier is the highest of its memberships, its claim
// included.
func (mod *Module) TierOf(id *astral.Identity) (tier user.Tier, ok bool) {
	ac := mod.ActiveContract()
	if ac == nil || id.IsZero() {
		return "", false
	}

	contracts, err := mod.ActiveNodeContracts(ac.Issuer)
	if err != nil {
		return "", false
	}

	for _, c := range contracts {
		// note: ActiveNodeContracts holds memberships only, so each has a tier.
		t, _ := user.ContractTier(c.Contract)
		if c.Subject.IsEqual(id) && slices.Index(user.Tiers, t) > slices.Index(user.Tiers, tier) {
			tier = t
		}
	}
	return tier, tier != ""
}

// AtLeast reports whether TierOf(id) ranks at floor or above, in the order of
// user.Tiers. It reports false for a floor that is no tier.
func (mod *Module) AtLeast(id *astral.Identity, floor user.Tier) bool {
	tier, ok := mod.TierOf(id)
	return ok && floor.IsValid() && slices.Index(user.Tiers, tier) >= slices.Index(user.Tiers, floor)
}
