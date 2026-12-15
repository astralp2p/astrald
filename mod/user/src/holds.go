package user

import (
	"slices"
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

// Holds reports whether id holds action, a management permit: a Membership
// and a management contract of action to id that count now, each issued by
// the user or by a ManageSwarmAction holder within swarmstate.MaxNodeLinks
// node-issued links of the user, id not expelled (c9_reader, c9_grant, child
// 4 read rule). See usermod.Module.Holds.
//
// note: reads the subject index of SwarmState, as IsSwarmMember does.
func (mod *Module) Holds(id *astral.Identity, action string) bool {
	until := mod.heldUntil(id, action).Time()
	return !until.IsZero() && until.After(mod.now())
}

// heldUntil returns when id stops holding action, read at mod.now (heldAt),
// or the zero time. It is zero on an unclaimed node, before Run builds the
// ban set, and for an action that is no management permit.
//
// note: it reads the contracts to id in SwarmState alone
// (swarmstate.ContractsTo) and skips those expired at the read, as the auth
// index does (expires_at > now). A management contract that only the auth
// index holds, stored or indexed outside SwarmState, grants nothing, though
// the index takes any contract SwarmState would admit (admitToIndex,
// TestHoldsReadsSwarmStateNotTheIndex).
// note: the read is at mod.now, the clock of IsSwarmMember and of the
// reactor loop, so observeSwarm reads the powers at its own clock.
func (mod *Module) heldUntil(id *astral.Identity, action string) astral.Time {
	swarmUser := mod.Identity()
	if swarmUser.IsZero() || id.IsZero() || !mod.bansBuilt() {
		return astral.Time{}
	}
	return mod.heldAt(swarmUser, id, action, mod.now())
}

// heldAt returns when id stops holding action at now: the earlier of the end
// of its Membership and the end of its management contracts of action that
// count (holdsUntil), or the zero time, also for an action that is no
// management permit.
func (mod *Module) heldAt(swarmUser, id *astral.Identity, action string, now time.Time) astral.Time {
	if !slices.Contains(user.ManagementActions, action) {
		return astral.Time{}
	}
	return earlier(
		mod.holdsUntil(swarmUser, id, memberAction, now, swarmstate.MaxNodeLinks),
		mod.holdsUntil(swarmUser, id, action, now, swarmstate.MaxNodeLinks),
	)
}
