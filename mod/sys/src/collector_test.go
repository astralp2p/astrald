package sys

import (
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	sysmod "github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/sys/src/power"
)

func TestMergePrefersThePlatform(t *testing.T) {
	detected := facts{osVersion: "Linux", memoryTotal: 1, power: power.State{
		Source: "external", HasBattery: true, Battery: sysapi.Battery{Level: 50, State: "charging"},
	}}

	if got := merge(sysmod.PlatformFacts{}, detected); got != detected {
		t.Fatalf("a silent platform changed the detected facts: %+v", got)
	}

	got := merge(sysmod.PlatformFacts{
		OSVersion: "Android 15", MemoryTotal: 2, PowerSource: "battery",
		BatteryReported: true, Battery: &sysapi.Battery{Level: 84, State: "discharging"},
	}, detected)
	want := facts{osVersion: "Android 15", memoryTotal: 2, power: power.State{
		Source: "battery", HasBattery: true, Battery: sysapi.Battery{Level: 80, State: "discharging"},
	}}
	if got != want {
		t.Fatalf("got %+v; want %+v", got, want)
	}

	if got := merge(sysmod.PlatformFacts{BatteryReported: true}, detected); got.power.HasBattery || got.power.Battery != (sysapi.Battery{}) {
		t.Fatalf("the platform reports no battery; got %+v", got)
	}
}

func TestMergeDropsAnOSVersionTheTypeCannotHold(t *testing.T) {
	if got := merge(sysmod.PlatformFacts{}, facts{osVersion: strings.Repeat("x", 256)}); got.osVersion != "" {
		t.Fatalf("kept an os version of %v bytes", len(got.osVersion))
	}
}
