package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitContract admits a signed contract. A membership rests on the swarm's
// user as its issuer, and a contract that names the member permit is a
// Membership or nothing. A management contract rests on its own rule
// (admitManagement). A hosting contract, one with a hosted_app or a
// host_mailbox permit, rests on its issuer, the host, as a member. Any other
// contract rests on a party that is the user or a member.
func admitContract(set View, swarmUser *astral.Identity, sc *auth.SignedContract) Verdict {
	if sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return Reject
	}

	// why: the entry comes from the network, and HasPermit reads every permit.
	if slices.Contains(sc.Permits, nil) {
		return Reject
	}

	// why strict: a contract that names the member permit is a Membership or
	// nothing (child 9 admission), so no contract carries the member permit
	// beside another one.
	// why the issuer: the user is fixed for the swarm, so a membership of
	// another issuer is never anchored.
	if len(sc.HasPermit(user.MemberAction{}.ObjectType())) > 0 {
		if !user.IsMembership(sc.Contract) || !sc.Issuer.IsEqual(swarmUser) {
			return Reject
		}
		return Accept
	}

	if NamesManagement(sc.Contract) {
		return admitManagement(set, swarmUser, sc)
	}

	// why the issuer: routing finds an app's host by the issuer of its
	// hosted_app contract (child 10), so only a member hosts an app; a
	// mailbox's hosting contract follows the same rule (c10_mailbox).
	// why not the user or the issuer as subject: no node makes the user, or
	// itself, its app or its mailbox. A member subject is refused by the index
	// guard, which may read the set; refusing it here would turn Accept into
	// Reject as the set grows.
	if namesHosting(sc.Contract) {
		if !isHostingContract(sc.Contract) || sc.Subject.IsEqual(swarmUser) || sc.Subject.IsEqual(sc.Issuer) {
			return Reject
		}
		return anchoredIf(IsMember(set, swarmUser, sc.Issuer))
	}

	if sc.Issuer.IsEqual(swarmUser) || sc.Subject.IsEqual(swarmUser) {
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, sc.Issuer) || IsMember(set, swarmUser, sc.Subject))
}

// hostingActions are the permits of a hosting contract: hosted_app, by which
// the issuer relays for its app, and host_mailbox, by which the issuer hosts
// its subject's mailbox.
var hostingActions = []string{
	apphost.HostedAppAction{}.ObjectType(),
	messaging.HostMailboxAction{}.ObjectType(),
}

// namesHosting reports whether c carries a hosting permit.
func namesHosting(c *auth.Contract) bool {
	return slices.ContainsFunc(hostingActions, func(a string) bool { return len(c.HasPermit(a)) > 0 })
}

// isHostingContract reports whether c is exactly the shape of a hosting
// contract: one hosting permit, Delegation 0, no constraints.
//
// why a local copy of apphost.IsHostedAppContract: swarmstate imports only
// astral-go, never mod/apphost.
func isHostingContract(c *auth.Contract) bool {
	if len(c.Permits) != 1 {
		return false
	}
	p := c.Permits[0]
	return slices.Contains(hostingActions, string(p.Action)) && p.Delegation == 0 &&
		(p.Constraints == nil || len(p.Constraints.Objects()) == 0)
}
