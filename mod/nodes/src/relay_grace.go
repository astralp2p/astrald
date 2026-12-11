package nodes

import (
	"errors"
	"sync"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// defaultRelayContractGrace bounds the wait of a swarm member's relayed query
// for the relay contract of its caller (D205).
// why 5 s: the contract reaches this node by a live swarm-state follow
// (mod/user/src/swarm_sync.go followPeer), which delivers in milliseconds over
// a link; the bound covers that delivery and one reopen of the follow after
// swarmRetryFirst (1 s). The caller's own query timeout still applies.
const defaultRelayContractGrace = 5 * time.Second

var (
	// errNoRelayContract ends a wait whose grace passed with no contract that permits the relay.
	errNoRelayContract = errors.New("no relay contract permits it")
	// errRelayReset ends a wait at the caller's Reset of the relayed query.
	errRelayReset = errors.New("the caller reset the query during the wait")
	// errRelayLinkClosed ends a wait at the close of the link the relay came over.
	errRelayLinkClosed = errors.New("the link closed during the wait")
)

// indexSignal wakes every waiter at the next contract the auth index adds.
// note: the zero value is ready to use.
type indexSignal struct {
	mu sync.Mutex
	// ch closes at the next index; nil while no waiter holds it.
	ch chan struct{}
}

// next returns the channel that closes at the next index.
func (s *indexSignal) next() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch == nil {
		s.ch = make(chan struct{})
	}
	return s.ch
}

// fire closes the channel of every current waiter.
// why a fresh channel per index: a waiter that takes the channel before its
// check sees every index after it, so no wakeup is lost.
func (s *indexSignal) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch != nil {
		close(s.ch)
		s.ch = nil
	}
}

// onContractIndexed wakes the relayed queries that wait for a contract.
func (mod *Module) onContractIndexed(*authapi.SignedContract) {
	mod.contractIndexed.fire()
}

// relayGrace returns how long a member's relay for caller waits for the
// caller's relay contract to relayer.
func (mod *Module) relayGrace(relayer, caller *astral.Identity) time.Duration {
	// why 0 on an unclaimed node: it follows no SwarmState, so no relay
	// contract whose subject is the relayer reaches it during a wait.
	if mod.User == nil || mod.User.Identity() == nil {
		return 0
	}
	// why 0 for the user, this node or a member: the auth index never indexes
	// a relay-for contract that one of them issued
	// (mod/user/src/relay_admission.go admitToIndex).
	if caller.IsEqual(mod.User.Identity()) || caller.IsEqual(mod.node.Identity()) || mod.User.IsSwarmMember(caller) {
		return 0
	}
	// why 0 when the caller's relay contract to relayer is indexed, active or
	// not: that contract already arrived, so no sync is pending and the wait
	// ends in the same refusal (D209, e2e route-outcomes relay_refused).
	// why only a contract to relayer: a contract to another relayer is not the
	// one this relay needs, and the one it needs can still be in flight.
	// note: a contract indexed after the first check is held here too;
	// authorizeWithin checks once more when this reports no wait.
	held, err := mod.Auth.HoldsContract(caller, relayer, &nodes.RelayForAction{})
	if err != nil {
		// why 0: a fault of the read refuses at once, as before the grace (D205).
		mod.log.Errorv(1, "cannot read the relay contracts of %v to %v: %v", caller, relayer, err)
		return 0
	}
	if held {
		return 0
	}
	return mod.relayContractGrace
}

// authorizeWithin runs authorize, and again after each contract this node
// indexes, until authorize passes or the wait ends: at the duration grace
// reports, when linkDone closes or when reset closes. A grace of 0 or less
// runs authorize once more and never waits. It returns how long it waited for
// an index, 0 for a pass with no wait, and the error that ended the check
// with no pass.
// why grace is a func, asked only after the first check fails: relayGrace
// reads the auth index (IsSwarmMember, HoldsContract), and a relay admitted
// at once, the common case on every cross-sibling call, must not pay for
// those reads.
// note: no lock is held across authorize, which walks the contract index.
// note: a nil linkDone or reset never closes.
func (mod *Module) authorizeWithin(grace func() time.Duration, linkDone, reset <-chan struct{}, authorize func() bool) (time.Duration, error) {
	start := time.Now()
	indexed := mod.contractIndexed.next()
	if authorize() {
		return 0, nil
	}
	wait := grace()
	if wait <= 0 {
		// why one more check: swarm-state sync can index the contract between
		// the first check and the grace read, which then finds it held and
		// reports no wait (D209, e2e app-contract-late-sibling).
		if authorize() {
			return 0, nil
		}
		return 0, errNoRelayContract
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return time.Since(start), errNoRelayContract
		case <-linkDone:
			return time.Since(start), errRelayLinkClosed
		case <-reset:
			return time.Since(start), errRelayReset
		case <-indexed:
		}
		indexed = mod.contractIndexed.next()
		if authorize() {
			return time.Since(start), nil
		}
	}
}
