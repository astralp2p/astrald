package sys

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	sysmod "github.com/astralp2p/astrald/mod/sys"
)

func TestMergePrefersThePlatform(t *testing.T) {
	detected := facts{osVersion: "Linux", memoryTotal: 1, power: power{
		source: "external", hasBattery: true, battery: sysapi.Battery{Level: 50, State: "charging"},
	}}

	if got := merge(sysmod.PlatformFacts{}, detected); got != detected {
		t.Fatalf("a silent platform changed the detected facts: %+v", got)
	}

	got := merge(sysmod.PlatformFacts{
		OSVersion: "Android 15", MemoryTotal: 2, PowerSource: "battery",
		BatteryReported: true, Battery: &sysapi.Battery{Level: 84, State: "discharging"},
	}, detected)
	want := facts{osVersion: "Android 15", memoryTotal: 2, power: power{
		source: "battery", hasBattery: true, battery: sysapi.Battery{Level: 80, State: "discharging"},
	}}
	if got != want {
		t.Fatalf("got %+v; want %+v", got, want)
	}

	if got := merge(sysmod.PlatformFacts{BatteryReported: true}, detected); got.hasBattery || got.battery != (sysapi.Battery{}) {
		t.Fatalf("the platform reports no battery; got %+v", got)
	}
}

func TestMergeDropsAnOSVersionTheTypeCannotHold(t *testing.T) {
	if got := merge(sysmod.PlatformFacts{}, facts{osVersion: strings.Repeat("x", 256)}); got.osVersion != "" {
		t.Fatalf("kept an os version of %v bytes", len(got.osVersion))
	}
}

// TestBundleHoldsTheDocumentedAttachments reads the bundle back as a consumer does.
func TestBundleHoldsTheDocumentedAttachments(t *testing.T) {
	full := facts{osVersion: "Ubuntu 24.04.1 LTS", memoryTotal: 1 << 34, power: power{
		source: "battery", hasBattery: true, battery: sysapi.Battery{Level: 80, State: "discharging"},
	}}
	if got, want := attachments(t, full), []string{
		"mod.sys.device_class", "mod.sys.device_os", "mod.sys.device_arch", "mod.sys.os_version",
		"mod.sys.hardware", "mod.sys.power_source", "mod.sys.battery", "mod.sys.astrald_version",
	}; !slices.Equal(got, want) {
		t.Fatalf("attachments %v; want %v", got, want)
	}
	if got, want := attachments(t, facts{power: power{source: "external"}}), []string{
		"mod.sys.device_class", "mod.sys.device_os", "mod.sys.device_arch",
		"mod.sys.hardware", "mod.sys.power_source", "mod.sys.astrald_version",
	}; !slices.Equal(got, want) {
		t.Fatalf("attachments without os version and battery %v; want %v", got, want)
	}
}

func attachments(t *testing.T, f facts) (types []string) {
	t.Helper()
	var buf bytes.Buffer
	if _, err := f.bundle().WriteTo(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	read := astral.NewBundle()
	if _, err := read.ReadFrom(&buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	for _, o := range read.Objects() {
		types = append(types, o.ObjectType())
	}
	return types
}
