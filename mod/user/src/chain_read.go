package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// memberAction is the permit of a Membership.
var memberAction = user.MemberAction{}.ObjectType()

// countsAt reports whether c, a Membership or a management contract in
// SwarmState, counts at now within links node-issued links (countsUntil).
func (mod *Module) countsAt(swarmUser *astral.Identity, c *auth.SignedContract, now time.Time, links int) bool {
	return mod.countsUntil(swarmUser, c, now, links).Time().After(now)
}

// holdsAt reports whether a contract of action to id counts at now within
// links node-issued links (holdsUntil).
func (mod *Module) holdsAt(swarmUser, id *astral.Identity, action string, now time.Time, links int) bool {
	return mod.holdsUntil(swarmUser, id, action, now, links).Time().After(now)
}

// countsUntil returns when c, a Membership or a management contract in
// SwarmState, stops counting, or the zero time when it does not count at
// now: it counts while it is in force, its subject is not expelled by
// swarmUser, and, when a node issued it, that issuer holds a Membership and a
// ManageSwarmAction contract that count within links-1 node-issued links
// (issuedUntil).
//
// note: it reads the ban set, so before Run builds it nothing counts
// (isExpelled fails closed).
func (mod *Module) countsUntil(swarmUser *astral.Identity, c *auth.SignedContract, now time.Time, links int) astral.Time {
	if mod.isExpelled(swarmUser, c.Subject) {
		return astral.Time{}
	}
	return mod.issuedUntil(swarmUser, c, now, links)
}

// issuedUntil is countsUntil without the ban on c's subject: the end of c
// cut at the end of its issuer's power, or the zero time when c is not in
// force at now, or a node issued it beyond links node-issued links, or that
// issuer's Membership or ManageSwarmAction contract does not count at now
// within links-1 links (c9_end: what a node issued is void once it loses the
// power; child 4 read rule).
//
// why the earliest end along the chain and the latest among alternatives: c
// counts while one chain under it counts, and a chain only while each of its
// links does.
// note: links falls by one per node-issued link, so a cycle of node-issued
// contracts ends.
func (mod *Module) issuedUntil(swarmUser *astral.Identity, c *auth.SignedContract, now time.Time, links int) astral.Time {
	switch {
	case !now.Before(c.ExpiresAt.Time()):
		return astral.Time{}
	case c.Issuer.IsEqual(swarmUser):
		return c.ExpiresAt
	case links <= 0:
		return astral.Time{}
	}
	return earlier(c.ExpiresAt, earlier(
		mod.holdsUntil(swarmUser, c.Issuer, memberAction, now, links-1),
		mod.holdsUntil(swarmUser, c.Issuer, manageSwarmAction, now, links-1),
	))
}

// holdsUntil returns the latest end (countsUntil) among the contracts of
// action to id in SwarmState that count at now within links node-issued
// links, or the zero time. action is user.MemberAction for the Memberships of
// id, else a management permit for the management contracts of that action.
//
// why swarmstate.Memberships for a Membership: it is the one definition of a
// Membership (c8_member), and the read only adds the clock, the bans and the
// chain bound to it, so every reader of the members agrees with
// activeMemberships.
// note: it reads SwarmState alone; a contract only the auth index holds
// counts for nothing.
func (mod *Module) holdsUntil(swarmUser, id *astral.Identity, action string, now time.Time, links int) (until astral.Time) {
	for _, c := range mod.contractsOf(swarmUser, id, action) {
		until = later(until, mod.countsUntil(swarmUser, c, now, links))
	}
	return until
}

// contractsOf returns the Memberships to id that rest on swarmUser
// (swarmstate.Memberships) when action is user.MemberAction, else the
// management contracts of action to id in SwarmState, in insertion order.
func (mod *Module) contractsOf(swarmUser, id *astral.Identity, action string) []*auth.SignedContract {
	if action == memberAction {
		return swarmstate.Memberships(mod.swarmState, swarmUser, id)
	}
	var found []*auth.SignedContract
	for _, c := range swarmstate.ContractsTo(mod.swarmState, id) {
		if a, ok := user.ManagementOf(c.Contract); ok && a == action {
			found = append(found, c)
		}
	}
	return found
}

// earlier returns the earlier of a and b.
func earlier(a, b astral.Time) astral.Time {
	if b.Time().Before(a.Time()) {
		return b
	}
	return a
}

// later returns the later of a and b.
func later(a, b astral.Time) astral.Time {
	if b.Time().After(a.Time()) {
		return b
	}
	return a
}
