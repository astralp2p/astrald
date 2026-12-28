// Package device offers the facts about the device the node runs on as the
// native service sys.
//
// A fact flows one way. The host platform reports it in a Platform, or the node
// detects it with the packages system and power. A Provider merges the two,
// field by field, and offers the result when it differs from the last offering.
//
// The Platform is shared, under its own mutex. The offered facts are written by
// the goroutine of Register, then of Run, and read by any. The rest of a
// Provider belongs to that one goroutine.
//
// Contract: .ai/system/protocols/sys/README.md#device
package device

import (
	"cmp"
	"context"
	"sync/atomic"
	"time"

	servicesapi "github.com/astralp2p/astral-go/api/services"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/sys/src/power"
	"github.com/astralp2p/astrald/mod/sys/src/system"
)

// Provider answers for the service sys with the device facts.
type Provider struct {
	platform     *Platform
	osVersion    string // as detected; "": not known
	memoryTotal  uint64 // as detected; 0: not known
	power        *power.Meter
	registration services.Registration

	// offered is what Evaluate answers; it is set before the registration.
	offered atomic.Pointer[facts]
}

var _ services.Evaluator = &Provider{}

// Register reads the device facts and makes the node the provider of the sys
// service. Run keeps the offering up to date.
func Register(s services.Module) (*Provider, error) {
	return register(s, HostPlatform, power.Read)
}

// register is Register with the two sources of facts that change: the platform,
// which can be nil, and the reader of the power state.
func register(s services.Module, platform *Platform, readPower func() power.State) (*Provider, error) {
	if platform == nil {
		platform = NewPlatform()
	}
	p := &Provider{
		platform:    platform,
		osVersion:   system.OSVersion(),
		memoryTotal: system.MemoryTotal(),
		power:       power.NewMeter(readPower, platform.Report().Power),
	}
	first, _ := p.next()
	p.offered.Store(&first)

	var err error
	p.registration, err = s.RegisterNative([]string{sysapi.Service}, p)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Evaluate offers the device facts to every caller.
func (p *Provider) Evaluate(*astral.Identity, string) *servicesapi.Update {
	return &servicesapi.Update{Available: true, Info: p.offered.Load().bundle()}
}

// Run offers the device facts as they change, until ctx ends.
func (p *Provider) Run(ctx context.Context) {
	for {
		refreshIn := p.advertise()
		select {
		case <-ctx.Done():
			return
		case <-time.After(refreshIn):
			p.power.Refresh()
		case <-p.platform.Changed():
		}
	}
}

// advertise offers the present facts when they differ from the offered ones. It
// returns how long until the power state is to be read again.
//
// why compare first: an answer that Changed prompts reaches every follower, even
// when nothing differs.
func (p *Provider) advertise() (refreshIn time.Duration) {
	next, refreshIn := p.next()
	if next != *p.offered.Load() {
		p.offered.Store(&next)
		p.registration.Changed()
	}
	return refreshIn
}

// next returns the facts to offer, a reported fact before a detected one, and how
// long until the power state is to be read again.
//
// note: the caller offers the returned facts; see power.Meter.Offer.
func (p *Provider) next() (f facts, refreshIn time.Duration) {
	report := p.platform.Report()
	f.osVersion = cmp.Or(report.OSVersion, p.osVersion)
	f.memoryTotal = cmp.Or(report.MemoryTotal, p.memoryTotal)
	f.power, refreshIn = p.power.Offer(report.Power)
	return f, refreshIn
}
