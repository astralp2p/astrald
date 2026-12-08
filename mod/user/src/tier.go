package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TierOf returns the highest tier among id's active memberships that the local
// user issued, unless the user expelled id. It returns false for a zero id, on
// an unclaimed node, and when the memberships or the ban store cannot be read.
//
// why the highest tier: the auth walk honours every valid contract at once and
// the tiers are nested, so the union of a node's memberships is its highest one.
// note: demotion is only by expel or by expiry of the higher membership.
// note: TierOf answers ok exactly for the identities IsSwarmMember admits; it
// reads the same memberships and the same ban store.
// note: on a claimed node, this node's own tier is the claim's, Privileged. A
// rule that must refuse this node checks it before the tier.
func (mod *Module) TierOf(id *astral.Identity) (user.Tier, bool) {
	ac := mod.ActiveContract()
	if id.IsZero() || ac == nil {
		return "", false
	}

	contracts, err := mod.findMemberships(ac.Issuer)
	if err != nil {
		return "", false
	}

	expelled, err := mod.readExpelledSet(ac.Issuer)
	if err != nil {
		return "", false
	}
	if _, banned := expelled[id.String()]; banned {
		return "", false
	}

	var best user.Tier
	for _, c := range contracts {
		if !c.Subject.IsEqual(id) {
			continue
		}
		tier, ok := user.ContractTier(c.Contract)
		if ok && (best == "" || usermod.AtLeast(tier, best)) {
			best = tier
		}
	}
	return best, best != ""
}

// tierAtLeast reports whether id holds a membership at tier min or above.
func (mod *Module) tierAtLeast(id *astral.Identity, min user.Tier) bool {
	tier, ok := mod.TierOf(id)
	return ok && usermod.AtLeast(tier, min)
}

// hasTier reports whether tier is id's tier, its highest active membership.
//
// why exact: each node-local tier clause answers for its own tier only, so
// every cell of the matrix has one handler that admits it.
func (mod *Module) hasTier(id *astral.Identity, tier user.Tier) bool {
	t, ok := mod.TierOf(id)
	return ok && t == tier
}

// isPrivileged reports whether id holds a Privileged membership.
//
// note: this node itself is Privileged on a claimed node.
func (mod *Module) isPrivileged(id *astral.Identity) bool {
	return mod.tierAtLeast(id, user.TierPrivilegedMember)
}
