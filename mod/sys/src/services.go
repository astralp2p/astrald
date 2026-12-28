package sys

import (
	"context"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/sys"
)

const (
	// powerPollInterval is how often the node reads its power state.
	powerPollInterval = 30 * time.Second
	// levelInterval is the least time between two updates that change the battery
	// level alone.
	levelInterval = 60 * time.Second
)

// HostPlatform carries the facts the host platform reports. A platform wrapper
// sets it before the node runs; it is nil elsewhere.
//
// note: the hooks in mobile/node.go are set the same way.
var HostPlatform *sys.Platform

// Prepare reads the device facts and registers the node as the provider of the
// sys service.
func (mod *Module) Prepare(context.Context) error {
	mod.detected.osVersion, mod.detected.memoryTotal = detectSystem()
	mod.detected.power = mod.detectPower()
	first := merge(mod.platform.Facts(), mod.detected)
	mod.offered.Store(&first)

	if mod.Services == nil {
		mod.log.Logv(1, "no services module; the device facts are not advertised")
		return nil
	}
	reg, err := mod.Services.RegisterNative([]string{sysapi.Service}, mod)
	if err != nil {
		return err
	}
	mod.registration = reg
	return nil
}

// Evaluate offers the device facts to every caller.
func (mod *Module) Evaluate(*astral.Identity, string) *services.Update {
	return &services.Update{Available: true, Info: mod.offered.Load().bundle()}
}

// advertise offers the present facts when they differ from the offered ones. It
// returns how long it holds back a change of the battery level alone, or 0.
//
// why compare first: an answer that Changed prompts reaches every follower, even
// when nothing differs.
func (mod *Module) advertise() (held time.Duration) {
	next, offered := merge(mod.platform.Facts(), mod.detected), *mod.offered.Load()
	if next == offered {
		return 0
	}
	if next.onlyLevelDiffers(offered) {
		if held = levelInterval - time.Since(mod.levelAt); held > 0 {
			return held
		}
	}

	if next.battery.Level != offered.battery.Level {
		mod.levelAt = time.Now()
	}
	mod.offered.Store(&next)
	if mod.registration != nil {
		mod.registration.Changed()
	}
	return 0
}

// follow advertises the device facts as they change, until ctx ends.
func (mod *Module) follow(ctx context.Context) {
	poll := time.NewTicker(powerPollInterval)
	defer poll.Stop()

	for {
		var due <-chan time.Time
		if held := mod.advertise(); held > 0 {
			due = time.After(held)
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			mod.detected.power = mod.detectPower()
		case <-mod.platform.Changed():
		case <-due:
			// why: a poll may be due at the same instant, so the last reading can be a
			// poll interval old.
			mod.detected.power = mod.detectPower()
		}
	}
}
