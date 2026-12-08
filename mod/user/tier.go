package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/user"
)

// AtLeast reports whether tier t ranks at or above min. The rank is the
// position in user.Tiers, which lists the tiers lowest first.
//
// why: one ranking for every module that reads a tier, so the order is
// decided in one place.
// why false for an invalid tier on either side: a tier the code does not know
// must never qualify (fail closed).
func AtLeast(t, min user.Tier) bool {
	i, j := slices.Index(user.Tiers, t), slices.Index(user.Tiers, min)
	return i >= 0 && j >= 0 && i >= j
}
