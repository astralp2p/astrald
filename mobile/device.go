package mobile

import (
	"errors"
	"fmt"
	"math"
	"slices"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	sysmod "github.com/astralp2p/astrald/mod/sys"
)

// The setters below report facts about the device, which the node offers its
// swarm in the sys service. Each works before Start, so the first offering holds
// the fact, and while the node runs. The node detects what is not reported.
//
// note: the device class has no setter; the build stamps it, see core.DeviceClass.

var (
	powerSources  = []string{sysapi.SourceExternal, sysapi.SourceBattery, sysapi.SourceUnknown}
	batteryStates = []string{sysapi.BatteryCharging, sysapi.BatteryDischarging, sysapi.BatteryFull, sysapi.BatteryNotCharging, sysapi.BatteryUnknown}
)

// SetOSVersion reports the operating system release, e.g. "Android 15". It
// refuses more than 255 bytes.
func (n *Node) SetOSVersion(version string) error {
	if len(version) > math.MaxUint8 {
		return fmt.Errorf("os version: %v bytes; want at most %v", len(version), math.MaxUint8)
	}
	n.platform.Update(func(f *sysmod.PlatformFacts) { f.OSVersion = version })
	return nil
}

// SetMemoryTotal reports the total memory in bytes.
func (n *Node) SetMemoryTotal(bytes int64) error {
	if bytes < 0 {
		return errors.New("memory total: negative")
	}
	n.platform.Update(func(f *sysmod.PlatformFacts) { f.MemoryTotal = uint64(bytes) })
	return nil
}

// SetPowerSource reports where the device draws power: "external", "battery" or
// "unknown".
func (n *Node) SetPowerSource(source string) error {
	if !slices.Contains(powerSources, source) {
		return fmt.Errorf("power source %q: want one of %v", source, powerSources)
	}
	n.platform.Update(func(f *sysmod.PlatformFacts) { f.PowerSource = source })
	return nil
}

// SetBattery reports the battery: its level, 0 to 100 percent, and its state,
// "charging", "discharging", "full", "not_charging" or "unknown". A device
// without a battery passes present false, and level and state are ignored.
func (n *Node) SetBattery(present bool, level int, state string) error {
	var battery *sysapi.Battery
	if present {
		if level < 0 || level > 100 {
			return fmt.Errorf("battery level %v: want 0 to 100", level)
		}
		if !slices.Contains(batteryStates, state) {
			return fmt.Errorf("battery state %q: want one of %v", state, batteryStates)
		}
		battery = &sysapi.Battery{Level: astral.Uint8(level), State: astral.String8(state)}
	}
	n.platform.Update(func(f *sysmod.PlatformFacts) { f.BatteryReported, f.Battery = true, battery })
	return nil
}
