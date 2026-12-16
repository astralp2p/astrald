package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// nodeIssuedPermits are the permits a membership that a node issues may carry.
var nodeIssuedPermits = []string{
	user.MemberAction{}.ObjectType(),
	user.ManageUserDataAction{}.ObjectType(),
}

// admitContract admits a signed contract. A membership rests on the swarm's
// user as its issuer, or on a member that holds the manage_swarm power, which
// issues a membership for the member permit and manage_user_data alone. A
// contract with a relay-for permit rests on its subject,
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
		if sc.Issuer.IsEqual(swarmUser) {
			return Accept
		}
		// why: a manager node admits a node with no more than the user data,
		// and the power to admit is the user's to give (join decision 5).
		if slices.ContainsFunc(sc.Permits, func(p *auth.Permit) bool {
			return !slices.Contains(nodeIssuedPermits, string(p.Action))
		}) {
			return Reject
		}
		return anchoredIf(holdsManageSwarm(set, swarmUser, sc.Issuer))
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
