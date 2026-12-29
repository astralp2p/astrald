package sys

import (
	"testing"
	"time"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/sys/src/device"
)

// TestANodeWithoutServicesAnswersTheOps: such a node starts, offers no service and
// keeps the facts of the ops up to date.
func TestANodeWithoutServicesAnswersTheOps(t *testing.T) {
	platform := device.NewPlatform()
	platform.Update(func(r *device.Report) { r.Power.Battery = &sysapi.Battery{} })
	device.HostPlatform = platform
	t.Cleanup(func() { device.HostPlatform = nil })

	loaded, err := Loader{}.Load(nil, nil, log.New(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	mod := loaded.(*Module)
	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	ctx, cancel := astral.NewContext(t.Context()).WithCancel()
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()

	battery := func() astral.Object {
		return routeSending(t, mod.OpBattery, localQuery(sysapi.MethodBattery), &astral.EOS{}).answer(t)
	}
	if _, refused := battery().(*astral.ErrorMessage); !refused {
		t.Fatal("sys.battery answers a battery the device does not have")
	}
	platform.Update(func(r *device.Report) { r.Power.Battery = &sysapi.Battery{Level: 80, State: sysapi.BatteryFull} })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, ok := battery().(*sysapi.Battery); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sys.battery never answers the battery the platform reported")
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}
