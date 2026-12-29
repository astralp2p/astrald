package sys

import (
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/sys/src/device"
)

// deviceModule is a module on a device whose platform reports what change sets.
func deviceModule(t *testing.T, change func(*device.Report)) *Module {
	t.Helper()
	platform := device.NewPlatform()
	platform.Update(change)
	device.HostPlatform = platform
	t.Cleanup(func() { device.HostPlatform = nil })
	mod, _, _ := freshModule()
	mod.device = device.NewProvider()
	return mod
}

// TestBatteryAnswersWhatTheServiceOffers: the level is in the steps of the
// service, not as the platform reports it.
func TestBatteryAnswersWhatTheServiceOffers(t *testing.T) {
	mod := deviceModule(t, func(r *device.Report) {
		r.Power.Battery = &sysapi.Battery{Level: 83, State: sysapi.BatteryDischarging}
	})
	w := routeSending(t, mod.OpBattery, localQuery(sysapi.MethodBattery), &astral.EOS{})
	got, ok := w.answer(t).(*sysapi.Battery)
	if !ok || *got != (sysapi.Battery{Level: 80, State: sysapi.BatteryDischarging}) {
		t.Fatalf("got %+v; want 80, discharging", got)
	}
}

func TestBatteryRefusesADeviceWithoutOne(t *testing.T) {
	mod := deviceModule(t, func(r *device.Report) { r.Power.Battery = &sysapi.Battery{} })
	w := routeSending(t, mod.OpBattery, localQuery(sysapi.MethodBattery), &astral.EOS{})
	if got := w.refusal(t); got != sysapi.ErrNoBattery.Error() {
		t.Fatalf("refusal %q; want %q", got, sysapi.ErrNoBattery)
	}
}

// TestTheDeviceOpsRefuseTheNetworkOrigin: a caller on another device sees the facts
// through the service alone, which the user can hide.
func TestTheDeviceOpsRefuseTheNetworkOrigin(t *testing.T) {
	mod := deviceModule(t, func(r *device.Report) {
		r.Power.Battery = &sysapi.Battery{Level: 83, State: sysapi.BatteryDischarging}
	})
	for method, op := range map[string]any{sysapi.MethodBattery: mod.OpBattery, sysapi.MethodDevice: mod.OpDevice} {
		q := localQuery(method)
		q.Extra.Set("origin", astral.OriginNetwork)
		want := astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()
		if got := routeSending(t, op, q, &astral.EOS{}).refusal(t); got != want {
			t.Fatalf("%v: refusal %q; want %q", method, got, want)
		}
	}
}
