package sys

import (
	"sync"

	"github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/sig"
)

// PlatformFacts holds the device facts a host platform, such as the Android app,
// reports. The node detects a fact that is not reported.
type PlatformFacts struct {
	OSVersion   string // "": not reported
	MemoryTotal uint64 // 0: not reported
	PowerSource string // "": not reported

	// BatteryReported tells a device without a battery, a nil Battery, from a
	// platform that does not report one.
	BatteryReported bool
	Battery         *sys.Battery
}

// Platform hands PlatformFacts from the host platform to the sys module. The
// zero value is ready to use.
//
// why a shared value and not a call into the module: the platform reports facts
// while the node still loads its modules.
type Platform struct {
	mu      sync.Mutex
	facts   PlatformFacts
	changed chan struct{}
}

// Update changes the reported facts and wakes the receiver of Changed.
func (p *Platform) Update(change func(*PlatformFacts)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.facts)
	sig.Notify(p.wake())
}

// Facts returns the facts reported last.
func (p *Platform) Facts() PlatformFacts {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.facts
}

// Changed wakes its one receiver after an Update. Updates it has not received
// yet arrive as one.
func (p *Platform) Changed() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.wake()
}

// wake returns the channel of Changed. The caller holds mu.
func (p *Platform) wake() chan struct{} {
	if p.changed == nil {
		p.changed = make(chan struct{}, 1)
	}
	return p.changed
}
