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
// issued by the user or by a member whose Membership and ManageSwarmAction
// contract in the set last as long and rest on the user within the rest of
// MaxNodeLinks (issuerRooted; c9_grant, c9_end).
//
// why NotYet and not Reject for a missing or shorter anchor: a fitting entry
// may still arrive, and a verdict that turns from Accept to Reject as the set
// grows would let two nodes keep different sets.
// note: the clock and the expulsions are the reader's (Holds).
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
	return anchoredIf(issuerRooted(set, swarmUser, sc.Contract, MaxNodeLinks-1))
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
	for _, sc := range ContractsTo(set, id) {
		if a, ok := user.ManagementOf(sc.Contract); ok && a == action {
			found = append(found, sc)
		}
	}
	return found
}

// lastsUntil reports whether one of contracts expires at t or later.
func lastsUntil(contracts []*auth.SignedContract, t astral.Time) bool {
	return firstLasting(contracts, t) != nil
}

// firstLasting returns the first of contracts that expires at t or later, or
// nil.
func firstLasting(contracts []*auth.SignedContract, t astral.Time) *auth.SignedContract {
	i := slices.IndexFunc(contracts, func(sc *auth.SignedContract) bool {
		return !sc.ExpiresAt.Time().Before(t.Time())
	})
	if i < 0 {
		return nil
	}
	return contracts[i]
}
