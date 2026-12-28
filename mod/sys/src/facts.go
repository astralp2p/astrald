package sys

import (
	"math"
	"runtime"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/sys"
)

// levelStep is the step the battery level is rounded down to.
const levelStep = 5

// power is where the device draws power and the battery it has. battery is zero
// without a battery.
type power struct {
	source     string
	hasBattery bool
	battery    sysapi.Battery
}

// facts holds the device facts that are read at run time. Two equal facts make
// equal offerings: the other facts belong to the build and the process.
type facts struct {
	osVersion   string // "": not known
	memoryTotal uint64 // 0: not known
	power
}

// merge returns the facts to offer: those the platform reports, else the
// detected ones.
func merge(p sys.PlatformFacts, detected facts) facts {
	f := detected
	if p.OSVersion != "" {
		f.osVersion = p.OSVersion
	}
	if p.MemoryTotal != 0 {
		f.memoryTotal = p.MemoryTotal
	}
	if p.PowerSource != "" {
		f.source = p.PowerSource
	}
	if p.BatteryReported {
		f.hasBattery, f.battery = p.Battery != nil, sysapi.Battery{}
		if p.Battery != nil {
			f.battery = *p.Battery
		}
	}

	f.battery.Level = min(f.battery.Level, 100) / levelStep * levelStep
	// note: a string8 holds 255 bytes; a longer one would fail the whole offering.
	if len(f.osVersion) > math.MaxUint8 {
		f.osVersion = ""
	}
	return f
}

// onlyLevelDiffers reports whether f and o differ in the battery level alone.
func (f facts) onlyLevelDiffers(o facts) bool {
	if f == o {
		return false
	}
	f.battery.Level = o.battery.Level
	return f == o
}

// bundle returns the attachments of the sys offering, in the order of
// .ai/system/protocols/sys/README.md.
func (f facts) bundle() *astral.Bundle {
	list := []astral.Object{
		&sysapi.DeviceClass{Class: astral.String8(core.BuildDeviceClass())},
		&sysapi.DeviceOS{OS: astral.String8(runtime.GOOS)},
		&sysapi.DeviceArch{Arch: astral.String8(runtime.GOARCH)},
	}
	if f.osVersion != "" {
		list = append(list, &sysapi.OSVersion{Version: astral.String8(f.osVersion)})
	}
	list = append(list,
		&sysapi.Hardware{
			CPUCores:    astral.Uint16(min(runtime.NumCPU(), math.MaxUint16)),
			MemoryTotal: astral.Uint64(f.memoryTotal),
		},
		&sysapi.PowerSource{Source: astral.String8(f.source)},
	)
	if f.hasBattery {
		battery := f.battery
		list = append(list, &battery)
	}
	list = append(list, &sysapi.AstraldVersion{Version: astral.String8(core.BuildVersion())})

	b := astral.NewBundle()
	_ = b.Append(list...)
	return b
}
