package device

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
	"github.com/astralp2p/astrald/mod/services"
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

// battery returns the battery a caller is offered, or nil.
func (f *fakeServices) battery() *sysapi.Battery {
	for _, o := range f.eval.Evaluate(nil, sysapi.Service).Info.Objects() {
		if b, ok := o.(*sysapi.Battery); ok {
			return b
		}
	}
	return nil
}

// testDevice is a registered Provider with the sources it follows.
type testDevice struct {
	*Provider
	services *fakeServices
	detected atomic.Pointer[power.State]
}

// newDevice returns a testDevice whose platform reports nothing and whose power state
// is s until detect changes it.
func newDevice(t *testing.T, s power.State) *testDevice {
	t.Helper()
	d := &testDevice{services: &fakeServices{}}
	d.detect(s)
	d.Provider = newProvider(nil, func() power.State { return *d.detected.Load() })
	if err := d.Register(d.services); err != nil {
		t.Fatalf("register: %v", err)
	}
	return d
}

func (d *testDevice) detect(s power.State) { d.detected.Store(&s) }

func (d *testDevice) nextFacts() facts { f, _ := d.next(); return f }

// follow runs d in the synctest bubble of the caller.
func (d *testDevice) follow(t *testing.T) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	go d.Run(ctx)
	synctest.Wait()
	return func() { cancel(); synctest.Wait() }
}

func onBattery(level astral.Uint8) power.State {
	return power.State{Source: "battery", Battery: sysapi.Battery{Level: level, State: "discharging"}}
}

func TestRegisterOffersSys(t *testing.T) {
	d := newDevice(t, onBattery(83))
	if !slices.Equal(d.services.names, []string{"sys"}) {
		t.Fatalf("registered %v; want sys", d.services.names)
	}
	if u := d.services.eval.Evaluate(nil, "sys"); !bool(u.Available) {
		t.Fatal("sys is not available")
	}
	if b := d.services.battery(); b == nil || b.Level != 80 {
		t.Fatalf("offered battery %+v; want level 80", b)
	}
}

func TestRegisterReturnsARefusal(t *testing.T) {
	refused := errors.New("name taken")
	if err := NewProvider().Register(&fakeServices{err: refused}); !errors.Is(err, refused) {
		t.Fatalf("register: %v; want %v", err, refused)
	}
}

func TestAPlatformReportWinsOverTheDetectedFacts(t *testing.T) {
	d := newDevice(t, power.State{Source: "external", Battery: sysapi.Battery{Level: 50, State: "charging"}})
	d.osVersion, d.memoryTotal = "Linux", 1

	if got, want := d.nextFacts(), (facts{osVersion: "Linux", memoryTotal: 1, power: *d.detected.Load()}); got != want {
		t.Fatalf("a silent platform changed the detected facts: got %+v; want %+v", got, want)
	}

	d.platform.Update(func(r *Report) {
		r.OSVersion, r.MemoryTotal, r.Power.Source = "Android 15", 2, "battery"
		r.Power.Battery = &sysapi.Battery{Level: 84, State: "discharging"}
	})
	if got, want := d.nextFacts(), (facts{osVersion: "Android 15", memoryTotal: 2, power: onBattery(80)}); got != want {
		t.Fatalf("got %+v; want %+v", got, want)
	}
}

// TestAPlatformReportIsAdvertisedAtOnce: everything but a level change alone
// reaches followers without waiting for a poll.
func TestAPlatformReportIsAdvertisedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice(t, power.State{Source: "external"})
		defer d.follow(t)()

		report := func(what string, want int32, change func(*Report)) {
			t.Helper()
			d.platform.Update(change)
			synctest.Wait()
			if got := d.services.changed.Load(); got != want {
				t.Fatalf("%v: %v updates; want %v", what, got, want)
			}
		}
		battery := func(level astral.Uint8, state astral.String8) func(*Report) {
			return func(r *Report) { r.Power.Battery = &sysapi.Battery{Level: level, State: state} }
		}
		report("the same facts", 0, func(*Report) {})
		report("a battery appears", 1, battery(83, "discharging"))
		report("the source changes", 2, func(r *Report) { r.Power.Source = "battery" })
		report("the state changes", 3, battery(83, "charging"))
		report("a level inside the step", 3, battery(81, "charging"))
		report("the battery goes", 4, func(r *Report) { r.Power.Battery = &sysapi.Battery{} })
		if b := d.services.battery(); b != nil {
			t.Fatalf("still offers battery %+v", b)
		}
		report("the memory changes", 5, func(r *Report) { r.MemoryTotal = 1 })
	})
}

// TestAHeldLevelIsAdvertised: levels the Meter holds back send one update, with
// the latest level.
func TestAHeldLevelIsAdvertised(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice(t, power.State{Source: "external"})
		defer d.follow(t)()

		for _, level := range []astral.Uint8{90, 85, 80, 75} {
			d.platform.Update(func(r *Report) {
				r.Power.Battery = &sysapi.Battery{Level: level, State: "discharging"}
			})
			synctest.Wait()
			if b := d.services.battery(); d.services.changed.Load() != 1 || b.Level != 90 {
				t.Fatalf("level %v: %v updates, level %v; want 1, at 90", level, d.services.changed.Load(), b.Level)
			}
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if b := d.services.battery(); d.services.changed.Load() != 2 || b.Level != 75 {
			t.Fatalf("%v updates, level %v; want 2, at 75", d.services.changed.Load(), b.Level)
		}
	})
}

// TestAPollFindsTheChargerUnplugged: a device whose platform reports nothing is
// polled.
func TestAPollFindsTheChargerUnplugged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDevice(t, power.State{Source: "external", Battery: sysapi.Battery{Level: 80, State: "charging"}})
		defer d.follow(t)()

		d.detect(onBattery(80))
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if b := d.services.battery(); d.services.changed.Load() != 1 || b.State != "discharging" {
			t.Fatalf("%v updates, battery %+v; want 1, discharging", d.services.changed.Load(), b)
		}
	})
}

// TestFactsFollowWithoutServices: a node without the services module keeps its
// facts up to date for the ops.
func TestFactsFollowWithoutServices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var detected atomic.Pointer[power.State]
		plugged, unplugged := power.State{Source: "external"}, onBattery(80)
		detected.Store(&plugged)
		d := &testDevice{Provider: newProvider(nil, func() power.State { return *detected.Load() })}
		defer d.follow(t)()

		if got := d.Power(); got != plugged {
			t.Fatalf("power %+v; want %+v", got, plugged)
		}
		detected.Store(&unplugged)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if got := d.Power(); got != unplugged {
			t.Fatalf("power %+v after a poll; want %+v", got, unplugged)
		}
	})
}
