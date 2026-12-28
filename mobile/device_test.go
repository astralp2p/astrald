package mobile

import (
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astrald/mod/sys/src/device"
)

func TestDeviceSettersReportBeforeStart(t *testing.T) {
	n := NewNode()
	for _, err := range []error{
		n.SetOSVersion("Android 15"),
		n.SetMemoryTotal(8 << 30),
		n.SetPowerSource(sysapi.SourceBattery),
		n.SetBattery(true, 83, sysapi.BatteryDischarging),
	} {
		if err != nil {
			t.Fatalf("a setter failed before Start: %v", err)
		}
	}

	r := n.platform.Report()
	if r.OSVersion != "Android 15" || r.MemoryTotal != 8<<30 || r.Power.Source != sysapi.SourceBattery {
		t.Fatalf("reported %+v", r)
	}
	if b := r.Power.Battery; b == nil || b.Level != 83 || b.State != sysapi.BatteryDischarging {
		t.Fatalf("reported battery %+v", b)
	}
	select {
	case <-n.platform.Changed():
	default:
		t.Fatal("the setters did not wake the sys module")
	}

	if err := n.SetBattery(false, -1, ""); err != nil {
		t.Fatalf("no battery: %v", err)
	}
	if b := n.platform.Report().Power.Battery; b == nil || *b != (sysapi.Battery{}) {
		t.Fatalf("reported battery %+v; want none", b)
	}
}

func TestDeviceSettersRefuseInvalidInput(t *testing.T) {
	n := NewNode()
	for name, err := range map[string]error{
		"long os version": n.SetOSVersion(strings.Repeat("x", 256)),
		"negative memory": n.SetMemoryTotal(-1),
		"power source":    n.SetPowerSource("solar"),
		"level below 0":   n.SetBattery(true, -1, sysapi.BatteryFull),
		"level above 100": n.SetBattery(true, 101, sysapi.BatteryFull),
		"battery state":   n.SetBattery(true, 50, "bulging"),
	} {
		if err == nil {
			t.Errorf("%v: accepted", name)
		}
	}
	if r := n.platform.Report(); r != (device.Report{}) {
		t.Fatalf("a refused value was reported: %+v", r)
	}
}
