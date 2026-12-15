package user

import (
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// memberSet is the local swarm member set the user module last published.
// nil before Run publishes the first set.
type memberSet struct {
	mu      sync.Mutex
	members map[string]*astral.Identity
	// expiry republishes the set at the earliest member expiry; nil when none is armed.
	expiry *time.Timer
}

// expiryMargin delays the republish past the expiry, so the read of the
// members, which compares the expiry with the time of the read, already omits
// the member.
const expiryMargin = time.Second

// publishSwarm recomputes LocalSwarm and emits one SwarmMemberJoined or
// SwarmMemberLeft per node whose membership differs from the last published
// set. It emits nothing before the first set is recorded.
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

// recordSwarm records the current member set as published, without events.
func (mod *Module) recordSwarm() {
	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	mod.swarm.members = identitySet(mod.LocalSwarm())
	mod.armExpiry()
}

// armExpiry replaces the expiry timer with one that republishes the set at the
// earliest member expiry, and arms none when no member contract expires.
// The caller holds swarm.mu.
//
// why one stored timer: every publish re-arms, and unstopped timers would pile up.
func (mod *Module) armExpiry() {
	mod.stopExpiry()
	next := mod.nextMemberExpiry()
	if next.IsZero() {
		return
	}
	mod.swarm.expiry = time.AfterFunc(next.Sub(mod.now())+expiryMargin, mod.publishSwarm)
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
	contracts, err := mod.ActiveNodeContracts()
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

// onContractIndexed runs after a contract enters the auth index, on any path
// that indexes it. A hosted_app contract whose issuer is this node enters
// SwarmState. A membership republishes the member set and runs the sibling
// linker.
//
// why the mirror: apphost and messaging index the hosted_app contracts of the
// identities this node hosts and know nothing of SwarmState, so their host
// adds them; the hosted_app contract of another host comes from that host.
// why not a mailbox's hosting contract: only its host serves the mailbox, so
// no sibling reads it (mod/messaging indexes only what it provisioned).
// note: the store indexes each entry it adds, and the index runs no callback
// for a contract it holds, so the mirror and the store end after one round.
// why the linker: a membership pulled from SwarmState or issued by an op must
// give its subject a link task.
// why not before ready: the auth indexer may index before Run sets the context
// the linker queries with, and Run runs the linker for the active contract.
// fixme: a membership indexed between that linker run and ready gets its link
// task only at the next linker run.
func (mod *Module) onContractIndexed(signed *auth.SignedContract) {
	if grantsAppHosting(signed.Contract) && signed.Issuer.IsEqual(mod.node.Identity()) {
		mod.addSwarmEntry(signed)
	}
	if !user.IsMembership(signed.Contract) {
		return
	}
	mod.publishSwarm()
	select {
	case <-mod.ready:
		mod.runSiblingLinker()
	default:
	}
}

func identitySet(list []*astral.Identity) map[string]*astral.Identity {
	set := make(map[string]*astral.Identity, len(list))
	for _, id := range list {
		set[id.String()] = id
	}
	return set
}
