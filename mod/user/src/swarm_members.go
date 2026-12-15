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
// why a member that joins or leaves holding powers also changes power: a
// node outside the set holds none (heldUntil).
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
// SwarmMemberPowerChanged per node whose powers differ, a node outside a set
// holding none. list holds the members of next in insertion order.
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
		if prev[m.id.String()].powers != m.powers {
			mod.Events.Emit(&user.SwarmMemberPowerChanged{NodeID: m.id})
		}
	}
	for k, m := range prev {
		if _, ok := next[k]; !ok && m.powers != 0 {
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
// stays until its last Membership expires, so an earlier expiry is no wake.
// why not this node's Membership: its lapse belongs to the active contract's
// lifecycle, not to a member change.
// why the powers of every member, this node's included: a lapse of this
// node's ManageSwarmAction voids at read what it granted (heldUntil), which
// changes the powers of other members.
func (mod *Module) readMembers(now time.Time) (list []memberState, wake time.Time, err error) {
	contracts, err := mod.activeMemberships(now)
	if err != nil {
		return nil, time.Time{}, err
	}
	last := map[string]time.Time{}
	for _, sc := range contracts {
		if mod.applying(sc) {
			return nil, time.Time{}, errApplying
		}
		k := sc.Subject.String()
		if _, ok := last[k]; !ok {
			list = append(list, memberState{id: sc.Subject})
		}
		if t := sc.ExpiresAt.Time(); t.After(last[k]) {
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
			if until := mod.heldUntil(m.id, action, 0).Time(); until.After(now) {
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

// onContractIndexed runs after a contract enters the auth index, on any path
// that indexes it. A hosted_app contract whose issuer is this node enters
// SwarmState.
//
// why the mirror: apphost and messaging index the hosted_app contracts of the
// identities this node hosts and know nothing of SwarmState, so their host
// adds them; the hosted_app contract of another host comes from that host.
// why not a mailbox's hosting contract: only its host serves the mailbox, so
// no sibling reads it (mod/messaging indexes only what it provisioned).
// note: the store indexes each entry it adds, and the index runs no callback
// for a contract it holds, so the mirror and the store end after one round.
// note: a Membership needs nothing here; observeSwarm reads it from
// SwarmState, whose OnApplied pokes the pass.
func (mod *Module) onContractIndexed(signed *auth.SignedContract) {
	if grantsAppHosting(signed.Contract) && signed.Issuer.IsEqual(mod.node.Identity()) {
		mod.addSwarmEntry(signed)
	}
}
