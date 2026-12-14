package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitManagement admits a management contract: exactly one management
// permit (user.ManagementOf), to a member that is neither the user nor the
// issuer, lasting no longer than a Membership of its subject in the set,
// issued by the user or by a member whose ManageSwarmAction contract in the
// set lasts as long (c9_grant, c9_end).
//
// why NotYet and not Reject for a missing or shorter anchor: a fitting entry
// may still arrive, and a verdict that turns from Accept to Reject as the set
// grows would let two nodes keep different sets.
// note: the 3-link bound and the clock are the reader's (Holds).
func admitManagement(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if _, ok := user.ManagementOf(sc.Contract); !ok ||
		sc.Subject.IsEqual(swarmUser) || sc.Subject.IsEqual(sc.Issuer) {
		return Reject
	}
	if !lastsUntil(Memberships(set, swarmUser, sc.Subject), sc.ExpiresAt) {
		return NotYet
	}
	if sc.Issuer.IsEqual(swarmUser) {
		return Accept
	}
	manageSwarm := user.ManageSwarmAction{}.ObjectType()
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) &&
		lastsUntil(managementTo(set, sc.Issuer, manageSwarm), sc.ExpiresAt))
}

// NamesManagement reports whether c carries a permit for any action in
// user.ManagementActions, whether or not c is a management contract.
//
// note: c must hold no nil permit; HasPermit reads every permit.
func NamesManagement(c *auth.Contract) bool {
	return c != nil && slices.ContainsFunc(user.ManagementActions, func(action string) bool {
		return len(c.HasPermit(action)) > 0
	})
}

// managementTo returns every management contract of action to id that the
// set holds, in insertion order, whoever issued it.
func managementTo(set View, id *astral.Identity, action string) (found []*auth.SignedContract) {
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || sc.IsNil() || !sc.Subject.IsEqual(id) {
			return true
		}
		if a, ok := user.ManagementOf(sc.Contract); ok && a == action {
			found = append(found, sc)
		}
		return true
	})
	return found
}

// lastsUntil reports whether one of contracts expires at t or later.
func lastsUntil(contracts []*auth.SignedContract, t astral.Time) bool {
	return slices.ContainsFunc(contracts, func(sc *auth.SignedContract) bool {
		return !sc.ExpiresAt.Time().Before(t.Time())
	})
}
