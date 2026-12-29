package sys_test

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/sys/src/device"
)

// TestAShellReadsTheDeviceFacts: sys.battery and sys.device answer a caller on the
// device with the attachments of the sys offering, follow a change, and refuse a
// member of the swarm on another device.
func TestAShellReadsTheDeviceFacts(t *testing.T) {
	phone := device.NewPlatform()
	phone.Update(func(r *device.Report) {
		r.Power.Source, r.Power.Battery = sysapi.SourceBattery, &sysapi.Battery{Level: 83, State: sysapi.BatteryDischarging}
	})
	config := nodetest.Config{"user": "", "apphost": ""}
	other := nodetest.Run(t, config)
	device.HostPlatform = phone
	n := nodetest.Run(t, config)
	device.HostPlatform = nil
	userID := joinSwarm(t, other, n)

	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	shell := sysclient.New(n.Identity(), core.NewClientAs(n.Node, userID))

	facts, err := shell.Device(ctx)
	if err != nil {
		t.Fatalf("sys.device: %v", err)
	}
	watch, err := servicescli.New(n.Identity(), core.NewClientAs(n.Node, userID)).WatchIn(ctx, services.ReachLocal, []string{sysapi.Service})
	if err != nil {
		t.Fatalf("follow sys: %v", err)
	}
	defer watch.Close()
	nodetest.WaitFor(t, "the offering", func() bool { return factsOf(watch, n.Identity()) != nil })
	offered := factsOf(watch, n.Identity())
	if len(facts) != len(offered) {
		t.Fatalf("sys.device answers %v facts; the service offers %v", len(facts), len(offered))
	}
	for _, f := range facts {
		if got, want := idOf(t, f), idOf(t, offered[f.ObjectType()]); got != want {
			t.Errorf("%v differs from the offering", f.ObjectType())
		}
	}

	phone.Update(func(r *device.Report) { r.Power.Battery = &sysapi.Battery{Level: 83, State: sysapi.BatteryCharging} })
	nodetest.WaitFor(t, "the charging battery", func() bool {
		b, err := shell.Battery(ctx)
		return err == nil && *b == sysapi.Battery{Level: 80, State: sysapi.BatteryCharging}
	})
	phone.Update(func(r *device.Report) { r.Power.Battery = &sysapi.Battery{} })
	nodetest.WaitFor(t, "no battery", func() bool {
		_, err := shell.Battery(ctx)
		return errors.Is(err, sysapi.ErrNoBattery)
	})

	remote := sysclient.New(n.Identity(), core.NewClientAs(other.Node, other.Identity()))
	refused := astral.NewErrOriginNotAllowed(astral.OriginNetwork)
	if _, err := remote.Device(ctx); !errors.Is(err, refused) {
		t.Errorf("sys.device from another node: %v; want %v", err, refused)
	}
	if _, err := remote.Battery(ctx); !errors.Is(err, refused) {
		t.Errorf("sys.battery from another node: %v; want %v", err, refused)
	}
}

func idOf(t *testing.T, o astral.Object) string {
	t.Helper()
	if o == nil {
		return ""
	}
	id, err := astral.ResolveObjectID(o)
	if err != nil {
		t.Fatalf("object id of %v: %v", o.ObjectType(), err)
	}
	return id.String()
}
