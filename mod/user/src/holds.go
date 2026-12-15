package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// The management permits Holds reads.
var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// maxGrantLinks bounds the node-issued links from a management contract to
// the user (c9_grant).
const maxGrantLinks = 3

// Holds reports whether id holds action, a management permit: an active
// management contract of action to id, id a member in force and not
// expelled, issued by the user or by a ManageSwarmAction holder within
// maxGrantLinks node-issued links of the user (c9_reader, c9_grant). See
// usermod.Module.Holds.
//
// note: reads the subject index of SwarmState, as IsSwarmMember does.
func (mod *Module) Holds(id *astral.Identity, action string) bool {
	return mod.heldUntil(id, action, 0).Time().After(time.Now())
}

// heldUntil returns the latest end among the management contracts of action
// to id that count at read, or the zero time. A contract counts while id is a
// member in force and not expelled (IsSwarmMember); one the user issued counts
// until its expiry; one a node issued counts, within maxGrantLinks node-issued
// links counted from links, until the earlier of its expiry and the end of its
// issuer's ManageSwarmAction (c9_reader, c9_end: what a node issued is void
// once it loses the power). It is zero on an unclaimed node and for an action
// that is no management permit.
//
// note: links bounds the recursion, so a cycle of node-issued grants ends.
// note: it reads the contracts to id in SwarmState alone
// (swarmstate.ContractsTo) and skips those expired at the read, as the auth
// index does (expires_at > now). A management contract that only the auth
// index holds, stored or indexed outside SwarmState, grants nothing, though
// the index takes any contract SwarmState would admit (admitToIndex,
// TestHoldsReadsSwarmStateNotTheIndex).
// note: the read is at mod.now, the clock of IsSwarmMember and of the
// reactor loop, so observeSwarm reads the powers at its own clock.
func (mod *Module) heldUntil(id *astral.Identity, action string, links int) (until astral.Time) {
	swarmUser := mod.Identity()
	if swarmUser.IsZero() || id.IsZero() || !mod.IsSwarmMember(id) {
		return until
	}
	now := mod.now()
	for _, c := range swarmstate.ContractsTo(mod.swarmState, id) {
		if a, ok := user.ManagementOf(c.Contract); !ok || a != action || !now.Before(c.ExpiresAt.Time()) {
			continue
		}
		end := c.ExpiresAt
		if !c.Issuer.IsEqual(swarmUser) {
			if links >= maxGrantLinks {
				continue
			}
			end = earlier(end, mod.heldUntil(c.Issuer, manageSwarmAction, links+1))
		}
		until = later(until, end)
	}
	return until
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
