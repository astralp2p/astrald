package sys

import (
	"math"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/sys/src/power"
	"github.com/astralp2p/astrald/mod/sys/src/system"
)

// levelStep is the step the battery level is rounded down to.
const levelStep = 5

// collector gathers the device facts that are read at run time. A fact comes from
// the host platform when it reports one, else from the packages power and system.
//
// note: one goroutine at a time uses a collector; platform alone is shared.
type collector struct {
	platform  *sys.Platform
	readPower func() power.State // power.Read in a node
	detected  facts
}

// newCollector returns a collector that has read nothing yet. A nil platform
// reports nothing.
func newCollector(platform *sys.Platform, readPower func() power.State) collector {
	if platform == nil {
		platform = &sys.Platform{}
	}
	return collector{platform: platform, readPower: readPower}
}

// detect reads every fact.
func (c *collector) detect() {
	c.detected.osVersion = system.OSVersion()
	c.detected.memoryTotal = system.MemoryTotal()
	c.detectPower()
}

// detectPower reads the power state again. The other facts stay the same while
// the node runs.
func (c *collector) detectPower() {
	c.detected.power = c.readPower()
}

// facts returns the present facts, in the form the sys service offers them.
func (c *collector) facts() facts {
	return merge(c.platform.Facts(), c.detected)
}

// changed wakes its one receiver after the platform reports a fact.
func (c *collector) changed() <-chan struct{} {
	return c.platform.Changed()
}

// merge returns the facts to offer: those the platform reports, else the
// detected ones.
func merge(p sys.PlatformFacts, detected facts) facts {
	f := detected
	if p.OSVersion != "" {
		f.osVersion = p.OSVersion
	}
	if p.MemoryTotal != 0 {
		f.memoryTotal = p.MemoryTotal
	}
	if p.PowerSource != "" {
		f.power.Source = p.PowerSource
	}
	if p.BatteryReported {
		f.power.HasBattery, f.power.Battery = p.Battery != nil, sysapi.Battery{}
		if p.Battery != nil {
			f.power.Battery = *p.Battery
		}
	}

	f.power.Battery.Level = min(f.power.Battery.Level, 100) / levelStep * levelStep
	// note: a string8 holds 255 bytes; a longer one would fail the whole offering.
	if len(f.osVersion) > math.MaxUint8 {
		f.osVersion = ""
	}
	return f
}
