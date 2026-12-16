package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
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
// contract with a hosted_app permit is rejected when its subject is the user or
// a member. Any other contract rests on a party that is the user or a member,
// so a hosted_app contract rests on its issuer, the app's host.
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

	// why: a node relays as the subject of its hosted_app contract, and no node
	// relays as the user or a member.
	if len(sc.HasPermit(apphost.HostedAppAction{}.ObjectType())) > 0 &&
		(sc.Subject.IsEqual(swarmUser) || IsMember(set, swarmUser, sc.Subject)) {
		return Reject
	}

	if sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) || IsMember(set, swarmUser, sc.Subject))
}
