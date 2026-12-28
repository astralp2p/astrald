package mobile

import (
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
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

	f := n.platform.Facts()
	if f.OSVersion != "Android 15" || f.MemoryTotal != 8<<30 || f.PowerSource != sysapi.SourceBattery {
		t.Fatalf("reported %+v", f)
	}
	if !f.BatteryReported || f.Battery == nil || f.Battery.Level != 83 || f.Battery.State != sysapi.BatteryDischarging {
		t.Fatalf("reported battery %+v", f.Battery)
	}
	select {
	case <-n.platform.Changed():
	default:
		t.Fatal("the setters did not wake the sys module")
	}

	if err := n.SetBattery(false, -1, ""); err != nil {
		t.Fatalf("no battery: %v", err)
	}
	if f := n.platform.Facts(); !f.BatteryReported || f.Battery != nil {
		t.Fatalf("reported battery %+v; want none", f.Battery)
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
	if f := n.platform.Facts(); f.BatteryReported || f.OSVersion != "" || f.MemoryTotal != 0 || f.PowerSource != "" {
		t.Fatalf("a refused value was reported: %+v", f)
	}
}
