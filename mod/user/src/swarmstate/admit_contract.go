package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitContract admits a signed contract. A membership rests on the swarm's
// user as its issuer. A contract with a relay-for permit rests on its subject,
// the app's host, as a member. Any other contract rests on a party that is the
// user or a member.
func admitContract(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return Reject
	}

	// why: the entry comes from the network, and HasPermit reads every permit.
	if slices.Contains(sc.Permits, nil) {
		return Reject
	}

	if user.IsMembership(sc.Contract) {
		// why: the user is fixed for the swarm, so a membership of another
		// issuer is never anchored.
		if !sc.Issuer.IsEqual(swarmUser) {
			return Reject
		}
		return Accept
	}

	// why: routing finds an app's host by the subject of its relay-for
	// contract, so only a member hosts an app.
	if len(sc.HasPermit(nodes.RelayForAction{}.ObjectType())) > 0 {
		return anchoredIf(IsMember(set, swarmUser, sc.Subject))
	}

	if sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) || IsMember(set, swarmUser, sc.Subject))
}
