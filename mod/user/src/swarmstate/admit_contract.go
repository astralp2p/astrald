package swarmstate

import (
	"errors"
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

	if !validClauses(sc.Contract) && (user.IsMembership(sc.Contract) || !awaitsType(sc.Contract)) {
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
			manager = ok && user.IsMembership(m.Contract) && validClauses(m.Contract) && m.Issuer.IsEqual(swarmUser) &&
				m.Subject.IsEqual(sc.Issuer) && len(m.HasClause(user.SwarmManagerRole{}.ObjectType())) > 0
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

// awaitsType reports whether the clauses of c that auth.ValidateClause refuses each name a type this node does not know.
//
// why the set takes such a contract: an app registers its types on each node by itself, so nodes meet the contract
// before the type or after it, and a Reject is final. The contract grants nothing where the type is unknown.
func awaitsType(c *auth.Contract) bool {
	return !slices.ContainsFunc(c.Clauses, func(p *auth.Clause) bool {
		err := auth.ValidateClause(p, false)
		return err != nil && !errors.Is(err, auth.ErrUnknownType)
	})
}
