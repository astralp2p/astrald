package user

import (
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// memberSet is the local swarm member set the user module last published.
// nil before Run publishes the first set.
type memberSet struct {
	mu      sync.Mutex
	members map[string]*astral.Identity
	// expiry pokes the reactor loop at the earliest member expiry; nil when none is armed.
	expiry *time.Timer
}

// publishSwarm recomputes LocalSwarm and emits one SwarmMemberJoined or
// SwarmMemberLeft per node whose membership differs from the last published
// set. It emits nothing before the first set is recorded. membersReactor is
// its one caller.
func (mod *Module) publishSwarm() {
	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	if mod.swarm.members == nil {
		return
	}
	next := identitySet(mod.LocalSwarm())
	for k, id := range next {
		if _, ok := mod.swarm.members[k]; !ok {
			mod.Events.Emit(&user.SwarmMemberJoined{NodeID: id})
		}
	}
	for k, id := range mod.swarm.members {
		if _, ok := next[k]; !ok {
			mod.Events.Emit(&user.SwarmMemberLeft{NodeID: id})
		}
	}
	mod.swarm.members = next
	mod.armExpiry()
}

// membersReactor publishes the member set and runs the sibling linker on every
// pass of the reactor loop, and adds no entry.
//
// why the loop: one signal, the loop's pass, covers every add to SwarmState,
// a change of the active contract and a membership expiry (armExpiry), which
// poke it.
type membersReactor struct{ mod *Module }

func (r membersReactor) React(*astral.Context, usermod.SwarmView) ([]astral.Object, error) {
	r.mod.publishSwarm()
	r.mod.runSiblingLinker()
	return nil, nil
}

// recordSwarm records the current member set as published, without events.
func (mod *Module) recordSwarm() {
	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	mod.swarm.members = identitySet(mod.LocalSwarm())
	mod.armExpiry()
}

// armExpiry replaces the expiry timer with one that pokes the reactor loop at
// the earliest member expiry, and arms none when no member contract expires.
// The caller holds swarm.mu.
//
// why one stored timer: every publish re-arms, and unstopped timers would pile up.
func (mod *Module) armExpiry() {
	mod.stopExpiry()
	next := mod.nextMemberExpiry()
	if next.IsZero() {
		return
	}
	mod.swarm.expiry = time.AfterFunc(next.Sub(mod.now()), mod.reactors.poke)
}

// stopExpiry stops the expiry timer. The caller holds swarm.mu.
func (mod *Module) stopExpiry() {
	if mod.swarm.expiry != nil {
		mod.swarm.expiry.Stop()
		mod.swarm.expiry = nil
	}
}

// nextMemberExpiry returns the earliest time at which a member other than this
// node leaves the swarm by expiry, or the zero time when none does.
//
// why the latest contract per subject: a member with an overlapping renewal
// stays in the swarm until its last contract expires.
// why not this node: a lapse of its own membership belongs to the active
// contract's lifecycle, not to a member change.
func (mod *Module) nextMemberExpiry() (next time.Time) {
	ac := mod.ActiveContract()
	if ac == nil {
		return
	}
	contracts, err := mod.ActiveNodeContracts(mod.Identity())
	if err != nil {
		return
	}
	last := map[string]time.Time{}
	for _, c := range contracts {
		if c.Subject.IsEqual(mod.node.Identity()) {
			continue
		}
		if t := c.ExpiresAt.Time(); t.After(last[c.Subject.String()]) {
			last[c.Subject.String()] = t
		}
	}
	for _, t := range last {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return
}

func identitySet(list []*astral.Identity) map[string]*astral.Identity {
	set := make(map[string]*astral.Identity, len(list))
	for _, id := range list {
		set[id.String()] = id
	}
	return set
}
