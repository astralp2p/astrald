package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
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
// note: reads the auth index, as IsSwarmMember does.
func (mod *Module) Holds(id *astral.Identity, action string) bool {
	return mod.heldUntil(id, action, 0).Time().After(time.Now())
}

// heldUntil returns the latest end among the management contracts of action
// to id that count at read, or the zero time. A contract counts while id is a
// member in force and not expelled (IsSwarmMember); one the user issued counts
// until its expiry; one a node issued counts, within maxGrantLinks node-issued
// links counted from links, until the earlier of its expiry and the end of its
// issuer's ManageSwarmAction (c9_reader, c9_end: what a node issued is void
// once it loses the power). It is zero on an unclaimed node, for an action
// that is no management permit, and when the contracts cannot be read.
//
// note: links bounds the recursion, so a cycle of node-issued grants ends.
func (mod *Module) heldUntil(id *astral.Identity, action string, links int) (until astral.Time) {
	swarmUser, proto := mod.Identity(), astral.New(action)
	if swarmUser.IsZero() || id.IsZero() || proto == nil || !mod.IsSwarmMember(id) {
		return until
	}
	contracts, err := mod.Auth.SignedContracts().WithSubject(id).WithAction(proto).Find(mod.ctx)
	if err != nil {
		return until // why: a lookup fault holds nothing
	}
	for _, c := range contracts {
		if a, ok := user.ManagementOf(c.Contract); !ok || a != action {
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
