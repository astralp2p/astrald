package core

import "testing"

func TestBuildDeviceClass(t *testing.T) {
	stamped := DeviceClass
	t.Cleanup(func() { DeviceClass = stamped })

	DeviceClass = ""
	if got := BuildDeviceClass(); got != "unknown" {
		t.Fatalf("unstamped build: class %q; want unknown", got)
	}
	DeviceClass = "mobile"
	if got := BuildDeviceClass(); got != "mobile" {
		t.Fatalf("stamped build: class %q; want mobile", got)
	}
}
