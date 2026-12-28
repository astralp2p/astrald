package sys

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/services"
	sysmod "github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/sys/src/power"
)

// fakeServices records one native registration and counts its Changed calls.
type fakeServices struct {
	names   []string
	eval    services.Evaluator
	changed atomic.Int32
	err     error
}

func (f *fakeServices) RegisterNative(names []string, e services.Evaluator) (services.Registration, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.names, f.eval = names, e
	return f, nil
}

func (f *fakeServices) Changed() { f.changed.Add(1) }
func (f *fakeServices) Close()   {}

// deviceModule is a prepared sys module that detects the power state last given
// to set, first p.
func deviceModule(t *testing.T, p power.State) (mod *Module, fake *fakeServices, set func(power.State)) {
	t.Helper()
	var state atomic.Pointer[power.State]
	set = func(p power.State) { state.Store(&p) }
	set(p)
	fake = &fakeServices{}
	// why no logger: one started in a synctest bubble never ends.
	mod = &Module{device: newCollector(nil, func() power.State { return *state.Load() })}
	mod.Services = fake
	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	return mod, fake, set
}

// offeredBattery returns the battery a caller is offered, or nil.
func offeredBattery(mod *Module) *sysapi.Battery {
	for _, o := range mod.Evaluate(nil, sysapi.Service).Info.Objects() {
		if b, ok := o.(*sysapi.Battery); ok {
			return b
		}
	}
	return nil
}

func onBattery(level astral.Uint8) power.State {
	return power.State{Source: "battery", HasBattery: true, Battery: sysapi.Battery{Level: level, State: "discharging"}}
}

func TestPrepareRegistersSys(t *testing.T) {
	mod, fake, _ := deviceModule(t, onBattery(83))
	if !slices.Equal(fake.names, []string{"sys"}) {
		t.Fatalf("registered %v; want sys", fake.names)
	}
	u := fake.eval.Evaluate(nil, "sys")
	if !bool(u.Available) {
		t.Fatal("sys is not available")
	}
	if b := offeredBattery(mod); b == nil || b.Level != 80 {
		t.Fatalf("offered battery %+v; want level 80", b)
	}
}

func TestPrepareWithoutServices(t *testing.T) {
	mod := &Module{log: log.New(nil), device: newCollector(nil, func() power.State { return power.State{} })}
	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	mod.device.detected.power.Source = "battery"
	mod.advertise() // must not reach a registration that does not exist
}

func TestPrepareReturnsARefusedRegistration(t *testing.T) {
	refused := errors.New("name taken")
	mod := &Module{log: log.New(nil), device: newCollector(nil, func() power.State { return power.State{} })}
	mod.Services = &fakeServices{err: refused}
	if err := mod.Prepare(t.Context()); !errors.Is(err, refused) {
		t.Fatalf("prepare: %v; want %v", err, refused)
	}
}

// follow runs mod.follow in the synctest bubble of the caller.
func follow(t *testing.T, mod *Module) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	go mod.follow(ctx)
	synctest.Wait()
	return func() { cancel(); synctest.Wait() }
}

// TestAPlatformReportIsAdvertisedAtOnce: everything but a level change alone
// reaches followers without waiting for a poll.
func TestAPlatformReportIsAdvertisedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mod, fake, _ := deviceModule(t, power.State{Source: "external"})
		defer follow(t, mod)()

		report := func(what string, want int32, change func(*sysmod.PlatformFacts)) {
			t.Helper()
			mod.device.platform.Update(change)
			synctest.Wait()
			if fake.changed.Load() != want {
				t.Fatalf("%v: %v updates; want %v", what, fake.changed.Load(), want)
			}
		}
		battery := func(level astral.Uint8, state astral.String8) func(*sysmod.PlatformFacts) {
			return func(f *sysmod.PlatformFacts) {
				f.BatteryReported, f.Battery = true, &sysapi.Battery{Level: level, State: state}
			}
		}
		report("the same facts", 0, func(*sysmod.PlatformFacts) {})
		report("a battery appears", 1, battery(83, "discharging"))
		report("the source changes", 2, func(f *sysmod.PlatformFacts) { f.PowerSource = "battery" })
		report("the state changes", 3, battery(83, "charging"))
		report("a level inside the step", 3, battery(81, "charging"))
		report("the battery goes", 4, func(f *sysmod.PlatformFacts) { f.Battery = nil })
		if b := offeredBattery(mod); b != nil {
			t.Fatalf("still offers battery %+v", b)
		}
	})
}

// TestTheLevelAloneIsRateLimited: level changes send one update per 60 s, with
// the latest level.
func TestTheLevelAloneIsRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mod, fake, _ := deviceModule(t, power.State{Source: "external"})
		defer follow(t, mod)()

		level := func(l astral.Uint8) {
			mod.device.platform.Update(func(f *sysmod.PlatformFacts) {
				f.BatteryReported, f.Battery = true, &sysapi.Battery{Level: l, State: "discharging"}
			})
			synctest.Wait()
		}
		level(90)
		if fake.changed.Load() != 1 {
			t.Fatalf("the battery appeared: %v updates; want 1", fake.changed.Load())
		}
		for _, l := range []astral.Uint8{85, 80, 75} {
			time.Sleep(5 * time.Second)
			level(l)
		}
		if fake.changed.Load() != 1 {
			t.Fatalf("three levels in 15 s: %v updates; want none yet", fake.changed.Load()-1)
		}

		time.Sleep(44 * time.Second) // 59 s after the first level
		synctest.Wait()
		if fake.changed.Load() != 1 {
			t.Fatal("a held level went out before 60 s")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if b := offeredBattery(mod); fake.changed.Load() != 2 || b.Level != 75 {
			t.Fatalf("after 60 s: %v updates, level %v; want one more, at 75", fake.changed.Load(), b.Level)
		}
	})
}

// TestAHeldLevelThatReturnsIsNotSent: a level that is back at the offered one
// when its time comes sends nothing.
func TestAHeldLevelThatReturnsIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mod, fake, set := deviceModule(t, onBattery(80))
		defer follow(t, mod)()

		set(onBattery(75))
		time.Sleep(powerPollInterval)
		synctest.Wait()
		if fake.changed.Load() != 1 {
			t.Fatalf("the first level change: %v updates; want 1", fake.changed.Load())
		}
		set(onBattery(70))
		time.Sleep(powerPollInterval)
		synctest.Wait()
		set(onBattery(75))
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if fake.changed.Load() != 1 {
			t.Fatalf("%v updates; want no more", fake.changed.Load()-1)
		}
	})
}

// TestAPollFindsTheChargerUnplugged: a device whose platform reports nothing is
// polled.
func TestAPollFindsTheChargerUnplugged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		charging := sysapi.Battery{Level: 80, State: "charging"}
		mod, fake, set := deviceModule(t, power.State{Source: "external", HasBattery: true, Battery: charging})
		defer follow(t, mod)()

		set(onBattery(80))
		time.Sleep(powerPollInterval)
		synctest.Wait()
		if b := offeredBattery(mod); fake.changed.Load() != 1 || b.State != "discharging" {
			t.Fatalf("%v updates, battery %+v; want 1, discharging", fake.changed.Load(), b)
		}
	})
}
