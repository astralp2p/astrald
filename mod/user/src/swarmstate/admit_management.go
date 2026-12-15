package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitManagement admits a management contract: exactly one management
// permit (user.ManagementOf), issued by the swarm's user, to a subject whose
// Membership in the set lasts at least as long as the contract. A contract
// that names a management permit and is anything else is refused: only the
// user issues one, and its permit is not delegable.
//
// why NotYet and not Reject for a missing or shorter Membership: a fitting
// one may still arrive, and a verdict that turns from Accept to Reject as the
// set grows would let two nodes keep different sets.
// note: the clock and the bans are the reader's (Holds).
func admitManagement(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if _, ok := user.ManagementOf(sc.Contract); !ok || !sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Reject
	}
	return anchoredIf(membershipLasts(set, swarmUser, sc.Subject, sc.ExpiresAt))
}

// membershipLasts reports whether the set holds a Membership swarmUser issued
// to id that expires at t or later. It stops at the first one.
func membershipLasts(set View, swarmUser, id *astral.Identity, t astral.Time) bool {
	found := false
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		found = ok && user.IsMembership(sc.Contract) && sc.Issuer.IsEqual(swarmUser) && sc.Subject.IsEqual(id) &&
			!sc.ExpiresAt.Time().Before(t.Time())
		return !found
	})
	return found
}

// namesManagement reports whether c carries a permit for any action in
// user.ManagementActions, whether or not c is a management contract.
//
// note: c must hold no nil permit; HasPermit reads every permit.
func namesManagement(c *auth.Contract) bool {
	return slices.ContainsFunc(user.ManagementActions, func(action string) bool {
		return len(c.HasPermit(action)) > 0
	})
}
