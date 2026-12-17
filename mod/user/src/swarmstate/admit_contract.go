package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// nodeIssuedRoles are the roles a membership that a node issues may carry.
var nodeIssuedRoles = []string{
	user.SwarmMemberRole{}.ObjectType(),
	user.SwarmTrustedMemberRole{}.ObjectType(),
}

// admitContract admits a signed contract. A membership rests on the swarm's
// user as its issuer, or on a member that holds the manager role, which issues
// a membership for the member and trusted-member roles alone. A
// hosted_app contract to the user is rejected. Any other contract rests on a
// party that is the user or a member.
func admitContract(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return Reject
	}

	// why: the entry comes from the network, and HasClause reads every permit.
	if slices.Contains(sc.Clauses, nil) {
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
		return anchoredIf(holdsManagerRole(set, swarmUser, sc.Issuer))
	}

	// why: the issuer relays as the subject, and no node relays as the user.
	// note: a member subject is refused by the node's index (admitToIndex);
	// the set reads no membership that may arrive later.
	if len(sc.HasClause(apphost.HostedAppAction{}.ObjectType())) > 0 && sc.Subject.IsEqual(swarmUser) {
		return Reject
	}

	if sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) || IsMember(set, swarmUser, sc.Subject))
}
