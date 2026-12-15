package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitContract admits a signed contract. A Membership rests on the swarm's
// user as its issuer, and a contract that names the member permit is a
// Membership or nothing. A management contract rests on the swarm's user as its
// issuer, and its subject is not the user. A contract with a relay-for permit
// rests on its subject, the app's host, as a member. Any other contract rests
// on a party that is the user or a member.
func admitContract(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return Reject
	}

	// why: the entry comes from the network, and HasPermit reads every permit.
	if slices.Contains(sc.Permits, nil) {
		return Reject
	}

	// why strict: no contract carries the member permit beside another
	// permit, and the user is fixed for the swarm, so a Membership of another
	// issuer is never anchored.
	if len(sc.HasPermit(user.MemberAction{}.ObjectType())) > 0 {
		if !user.IsMembership(sc.Contract) || !sc.Issuer.IsEqual(swarmUser) {
			return Reject
		}
		return Accept
	}

	// why no shape rule: the user issues one permit with Delegation 0 by
	// convention (user.NewManagementContract), and no code enforces it.
	// why no Membership rule: whether the subject holds the power is the walk's
	// question (AuthorizeManageSwarm), so the verdict reads the entry alone.
	if slices.ContainsFunc(user.ManagementActions, func(action string) bool { return len(sc.HasPermit(action)) > 0 }) {
		if !sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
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
