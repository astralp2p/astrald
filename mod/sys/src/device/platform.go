package device

import (
	"sync"

	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/sys/src/power"
)

// HostPlatform carries the facts the host platform reports. A platform wrapper
// sets it before the node runs; it is nil elsewhere.
//
// note: the hooks in mobile/node.go are set the same way.
var HostPlatform *Platform

// Report holds the device facts a host platform, such as the Android app,
// reports. The node detects a fact that is not reported.
type Report struct {
	OSVersion   string // "": not reported
	MemoryTotal uint64 // 0: not reported
	Power       power.Report
}

// Platform hands the Report of the host platform to the node.
//
// why a shared value and not a call into the module: the platform reports facts
// while the node still loads its modules.
type Platform struct {
	mu      sync.Mutex
	report  Report
	changed chan struct{}
}

// NewPlatform returns a Platform that reports nothing yet.
func NewPlatform() *Platform {
	return &Platform{changed: sig.New()}
}

// Update changes the report and wakes the receiver of Changed.
func (p *Platform) Update(change func(*Report)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.report)
	sig.Notify(p.changed)
}

// Report returns the present report.
func (p *Platform) Report() Report {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.report
}

// Changed wakes its one receiver after an Update. Updates it has not received
// yet arrive as one.
func (p *Platform) Changed() <-chan struct{} {
	return p.changed
}
