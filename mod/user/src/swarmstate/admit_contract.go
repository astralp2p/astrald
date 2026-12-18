package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

var nodeIssuedRoles = []string{
	user.SwarmMemberRole{}.ObjectType(),
	user.SwarmTrustedMemberRole{}.ObjectType(),
}

// admitContract admits a membership the swarm's user issued, or one a manager
// issued for nodeIssuedRoles alone; any other contract rests on the user or a
// member as a party.
func admitContract(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return Reject
	}

	if slices.ContainsFunc(sc.Clauses, func(c *auth.Clause) bool { return auth.ValidateClause(c, false) != nil }) {
		return Reject
	}

	if user.IsMembership(sc.Contract) {
		if sc.Issuer.IsEqual(swarmUser) {
			return Accept
		}
		// why: only the user makes a manager.
		if slices.ContainsFunc(sc.Clauses, func(p *auth.Clause) bool {
			return !slices.Contains(nodeIssuedRoles, string(p.Type))
		}) {
			return Reject
		}
		manager := false
		set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
			m, ok := obj.(*auth.SignedContract)
			manager = ok && user.IsMembership(m.Contract) && m.Issuer.IsEqual(swarmUser) && m.Subject.IsEqual(sc.Issuer) &&
				len(m.HasClause(user.SwarmManagerRole{}.ObjectType())) > 0
			return !manager
		})
		return anchoredIf(manager)
	}

	// why: the issuer relays as the subject, and no node relays as the user.
	// note: a member subject is refused by the node's index (admitToIndex);
	// the set reads no membership that may arrive later.
	if len(sc.HasClause(apphost.HostedIdentityRole{}.ObjectType())) > 0 && sc.Subject.IsEqual(swarmUser) {
		return Reject
	}

	if sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) || IsMember(set, swarmUser, sc.Subject))
}
