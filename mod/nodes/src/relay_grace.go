package nodes

import (
	"sync"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
)

// relayContractGrace bounds the wait of a swarm member's relayed query for the
// relay contract of its caller (D205).
// why 5 s: the contract reaches this node by a live swarm-state follow
// (mod/user/src/swarm_sync.go followPeer), which delivers in milliseconds over
// a link; the bound covers that delivery and one reopen of the follow after
// swarmRetryFirst (1 s). The caller's own query timeout still applies.
const relayContractGrace = 5 * time.Second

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

// authorizeWithin runs authorize, and again after each contract this node
// indexes, until authorize passes or grace ends. It returns whether authorize
// passed and how long it waited for an index; a pass at once waited 0.
// note: no lock is held across authorize, which walks the contract index.
func (mod *Module) authorizeWithin(grace time.Duration, authorize func() bool) (bool, time.Duration) {
	start := time.Now()
	indexed := mod.contractIndexed.next()
	if authorize() {
		return true, 0
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return false, time.Since(start)
		case <-indexed:
		}
		indexed = mod.contractIndexed.next()
		if authorize() {
			return true, time.Since(start)
		}
	}
}
