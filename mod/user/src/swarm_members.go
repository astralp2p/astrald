package user

import (
	"errors"
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// memberSet is the member set observeSwarm last emitted events for; nil
// members before Run records the first set (recordSwarm).
type memberSet struct {
	mu      sync.Mutex
	members map[string]memberState
}

// memberState is a member and the management permits it holds: bit i set
// when it holds user.ManagementActions[i] (Holds).
type memberState struct {
	id     *astral.Identity
	powers uint8
}

// errApplying answers a read of the members that finds a Membership, or a
// management contract to a member, whose OnAdded hooks still run.
var errApplying = errors.New("a swarm state entry of a member is still applying")

// observeSwarm diffs the members in force at now against the recorded set
// and emits SwarmMemberJoined, SwarmMemberLeft and SwarmMemberPowerChanged,
// links and prunes the siblings from the same set, and returns the next wake:
// the earliest future time at which a member other than this node leaves by
// expiry, or a management permit of a member ends. Zero: no timed wake.
// Before a set is recorded it records the set without events.
//
// It changes nothing and arms no wake while the bans are unknown, or while a
// Membership or a management contract of a member is still Applying: the
// OnApplied hook of that entry pokes the next pass.
//
// why one pass for every effect: the events, the link tasks and the wake
// read one set, so no reader acts on a member the others do not count yet.
// why no power change for a member that joins or leaves: its Joined or Left
// already tells every receiver to ask again (c8_power_signal; spec
// mod.user.swarm_member_power_changed).
// note: it runs on the reactor loop alone (runSwarmReactors), so the link
// tasks need no lock. A pass that read the members before a change may start
// a task for a former member; the change pokes the next pass (OnApplied,
// onActiveContractChanged), which stops it.
func (mod *Module) observeSwarm(now time.Time) time.Time {
	list, wake, err := mod.readMembers(now)
	if err != nil {
		mod.log.Logv(2, "observe the swarm: %v", err)
		return time.Time{}
	}
	next := memberMap(list)

	mod.swarm.mu.Lock()
	prev := mod.swarm.members
	mod.swarm.members = next
	mod.swarm.mu.Unlock()

	if prev != nil {
		mod.emitMemberChanges(prev, next, list)
	}
	ids := make([]*astral.Identity, len(list))
	for i, m := range list {
		ids[i] = m.id
	}
	mod.linkSiblings(ids)
	return wake
}

// emitMemberChanges emits one SwarmMemberJoined per member of next not in
// prev, one SwarmMemberLeft per member of prev not in next, then one
// SwarmMemberPowerChanged per member of both whose powers differ. list holds
// the members of next in insertion order.
func (mod *Module) emitMemberChanges(prev, next map[string]memberState, list []memberState) {
	for _, m := range list {
		if _, ok := prev[m.id.String()]; !ok {
			mod.Events.Emit(&user.SwarmMemberJoined{NodeID: m.id})
		}
	}
	for k, m := range prev {
		if _, ok := next[k]; !ok {
			mod.Events.Emit(&user.SwarmMemberLeft{NodeID: m.id})
		}
	}
	for _, m := range list {
		if o, ok := prev[m.id.String()]; ok && o.powers != m.powers {
			mod.Events.Emit(&user.SwarmMemberPowerChanged{NodeID: m.id})
		}
	}
}

// recordSwarm records the members in force now, with their powers, as the
// set observeSwarm diffs against, without events. A failed read records
// nothing, and the first pass that reads the members records them.
//
// why Run calls it before ready: an entry added between ready and the first
// pass still emits.
func (mod *Module) recordSwarm() {
	list, _, err := mod.readMembers(mod.now())
	if err != nil {
		return
	}
	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	mod.swarm.members = memberMap(list)
}

// readMembers returns the members in force at now (activeMemberships), each
// once in insertion order with its powers, and the next wake of observeSwarm.
// It fails with the error of activeMemberships, or with errApplying.
//
// why the latest Membership of a member: a member with an overlapping renewal
// stays until its last Membership stops counting, so an earlier end is no
// wake.
// why the end along the chain (countsUntil) and not the expiry: a Membership
// a holder issued stops counting once the holder's Membership or
// ManageSwarmAction ends, and the member leaves then (child 4 read rule).
// why not this node's Membership: its lapse belongs to the active contract's
// lifecycle, not to a member change.
// why the powers of every member, this node's included: a lapse of this
// node's ManageSwarmAction voids at read what it granted (heldAt), which
// changes the powers of other members.
func (mod *Module) readMembers(now time.Time) (list []memberState, wake time.Time, err error) {
	contracts, err := mod.activeMemberships(now)
	if err != nil {
		return nil, time.Time{}, err
	}
	swarmUser := mod.Identity()
	last := map[string]time.Time{}
	for _, sc := range contracts {
		if mod.applying(sc) {
			return nil, time.Time{}, errApplying
		}
		k := sc.Subject.String()
		if _, ok := last[k]; !ok {
			list = append(list, memberState{id: sc.Subject})
		}
		if t := mod.countsUntil(swarmUser, sc, now, swarmstate.MaxNodeLinks).Time(); t.After(last[k]) {
			last[k] = t
		}
	}

	for i := range list {
		m := &list[i]
		if !m.id.IsEqual(mod.node.Identity()) {
			wake = soonest(wake, last[m.id.String()])
		}
		if mod.powerApplying(m.id, now) {
			return nil, time.Time{}, errApplying
		}
		for bit, action := range user.ManagementActions {
			if until := mod.heldAt(swarmUser, m.id, action, now).Time(); until.After(now) {
				m.powers |= 1 << bit
				wake = soonest(wake, until)
			}
		}
	}
	return list, wake, nil
}

// powerApplying reports whether a management contract to id that is in
// force at now is still Applying.
func (mod *Module) powerApplying(id *astral.Identity, now time.Time) bool {
	for _, c := range swarmstate.ContractsTo(mod.swarmState, id) {
		if _, ok := user.ManagementOf(c.Contract); ok && now.Before(c.ExpiresAt.Time()) && mod.applying(c) {
			return true
		}
	}
	return false
}

// applying reports whether SwarmState holds sc with its OnAdded hooks still
// running (swarmstate.Store.Applying).
func (mod *Module) applying(sc *auth.SignedContract) bool {
	id, err := astral.ResolveObjectID(sc)
	return err == nil && mod.swarmState.Applying(id)
}

// memberMap returns list keyed by the String of each member, empty and not
// nil for an empty list.
func memberMap(list []memberState) map[string]memberState {
	set := make(map[string]memberState, len(list))
	for _, m := range list {
		set[m.id.String()] = m
	}
	return set
}
